import { conditionOperatorNeedsValue, isSupportedConditionOperator, canonicalizeConditionOperator } from "./if-else-config.js";
import { upstreamNodeIDs } from "./variable-selectors.js";

const NODE_TYPES = new Set(["trigger", "agent", "tool", "code", "if_else", "variable_aggregator", "assigner", "parameter_extractor", "end"]);
const VALUE_TYPES = new Set(["any", "null", "boolean", "number", "string", "list", "map"]);

export function validateWorkflow(state, options = {}) {
  const issues = [];
  if (!["fail_fast", "best_effort"].includes(state.failureStrategy ?? "fail_fast")) {
    addIssue(issues, "execution.failureStrategy");
  }
  const declaredChatVars = new Set(
    (Array.isArray(state.chatVariables) ? state.chatVariables : [])
      .map((variable) => String(variable?.name ?? "").trim())
      .filter(Boolean),
  );
  validateGraph(state.nodes ?? [], state.edges ?? [], issues, {
    nested: false,
    ownerNodeId: "",
    modelProviders: options.modelProviders ?? [],
    declaredChatVars,
  });
  validateHITLPlacement(state.nodes ?? [], state.edges ?? [], issues);
  return buildResult(issues);
}

export function nodeConfigurationIssues(node, options = {}) {
  const issues = [];
  validateNode(node, issues, { nested: false, ownerNodeId: "", modelProviders: options.modelProviders ?? [] });
  return issues;
}

function validateGraph(nodes, edges, issues, context) {
  if (nodes.length < 2) addIssue(issues, "graph.minimumNodes", context.ownerNodeId);
  if (edges.length === 0) addIssue(issues, "graph.noEdges", context.ownerNodeId);

  const nodeByID = new Map();
  const typeCounts = new Map();
  for (const node of nodes) {
    const displayID = context.ownerNodeId || node.id || "";
    if (!String(node.id ?? "").trim()) {
      addIssue(issues, "node.idRequired", displayID);
      continue;
    }
    if (nodeByID.has(node.id)) addIssue(issues, "node.duplicateId", displayID, { id: node.id });
    nodeByID.set(node.id, node);
    typeCounts.set(node.type, (typeCounts.get(node.type) ?? 0) + 1);
    validateNode(node, issues, { ...context, nodes, edges });
  }

  if ((typeCounts.get("trigger") ?? 0) !== 1) {
    addIssue(issues, "graph.triggerCount", context.ownerNodeId, { count: typeCounts.get("trigger") ?? 0 });
  }
  if ((typeCounts.get("end") ?? 0) !== 1) {
    addIssue(issues, "graph.endCount", context.ownerNodeId, { count: typeCounts.get("end") ?? 0 });
  }

  const normalizedEdges = [];
  const seenEdges = new Set();
  const branchHandles = new Map();
  for (const [index, rawEdge] of edges.entries()) {
    const edge = {
      id: rawEdge.id ?? `edge-${index}`,
      source: rawEdge.source ?? rawEdge.from,
      target: rawEdge.target ?? rawEdge.to,
      sourceHandle: rawEdge.sourceHandle ?? rawEdge.source_handle ?? "",
    };
    const source = nodeByID.get(edge.source);
    const target = nodeByID.get(edge.target);
    const displayID = context.ownerNodeId || source?.id || target?.id || "";
    if (!source) addIssue(issues, "graph.missingSource", displayID, { node: edge.source ?? "—" }, edge.id);
    if (!target) addIssue(issues, "graph.missingTarget", displayID, { node: edge.target ?? "—" }, edge.id);
    if (!source || !target) continue;
    normalizedEdges.push(edge);

    if (source.type === "end") addIssue(issues, "graph.endOutgoing", displayID, {}, edge.id);
    if (target.type === "trigger") addIssue(issues, "graph.triggerIncoming", context.ownerNodeId || target.id, {}, edge.id);
    if (source.type === "if_else" && !String(edge.sourceHandle).trim()) {
      addIssue(issues, "graph.ifElseHandleRequired", displayID, {}, edge.id);
    }
    if (source.type !== "if_else" && edge.sourceHandle) {
      addIssue(issues, "graph.unexpectedHandle", displayID, {}, edge.id);
    }

    const edgeKey = `${edge.source}\u0000${edge.target}\u0000${edge.sourceHandle}`;
    if (seenEdges.has(edgeKey)) addIssue(issues, "graph.duplicateEdge", displayID, {}, edge.id);
    seenEdges.add(edgeKey);
    if (edge.sourceHandle) {
      if (!branchHandles.has(edge.source)) branchHandles.set(edge.source, new Set());
      branchHandles.get(edge.source).add(String(edge.sourceHandle));
    }
  }

  for (const node of nodes) {
    if (node.type !== "if_else") continue;
    const config = configOf(node);
    const validHandles = new Set([
      ...(config?.cases ?? []).map((conditionCase) => String(conditionCase.id ?? "")),
      String(config?.else_case_id ?? "else"),
    ]);
    for (const handle of branchHandles.get(node.id) ?? []) {
      if (!validHandles.has(handle)) {
        addIssue(issues, "graph.invalidBranchHandle", context.ownerNodeId || node.id, { handle });
      }
    }
    for (const handle of validHandles) {
      if (handle && !(branchHandles.get(node.id)?.has(handle))) {
        addIssue(issues, "graph.branchUnconnected", context.ownerNodeId || node.id, { handle });
      }
    }
  }

  for (const edge of normalizedEdges) {
    const source = nodeByID.get(edge.source);
    if (!isLoopBackEdge(source, edge)) continue;
    const nonLoopEdges = normalizedEdges.filter((candidate) => candidate !== edge && !isLoopBackEdge(nodeByID.get(candidate.source), candidate));
    if (!traverse(edge.target, adjacency(nonLoopEdges, "source", "target")).has(edge.source)) {
      addIssue(issues, "config.ifElse.loop", context.ownerNodeId || edge.source, {}, edge.id);
    }
  }

  const cycleNodes = findCycleNodes(nodeByID, normalizedEdges.filter((edge) => !isLoopBackEdge(nodeByID.get(edge.source), edge)));
  for (const nodeID of cycleNodes) addIssue(issues, "graph.cycle", context.ownerNodeId || nodeID);

  const triggers = nodes.filter((node) => node.type === "trigger");
  const ends = nodes.filter((node) => node.type === "end");
  if (triggers.length === 1 && ends.length === 1) {
    const successors = adjacency(normalizedEdges, "source", "target");
    const predecessors = adjacency(normalizedEdges, "target", "source");
    const reachable = traverse(triggers[0].id, successors);
    const reachesEnd = traverse(ends[0].id, predecessors);
    for (const node of nodes) {
      const displayID = context.ownerNodeId || node.id;
      if (!reachable.has(node.id)) addIssue(issues, "graph.unreachable", displayID, { node: node.id });
      if (!reachesEnd.has(node.id)) addIssue(issues, "graph.cannotReachEnd", displayID, { node: node.id });
    }
  }
}

function validateNode(node, issues, context) {
  const nodeID = context.ownerNodeId || node.id || "";
  if (!NODE_TYPES.has(node.type)) {
    addIssue(issues, "node.unsupportedType", nodeID, { type: node.type ?? "—" });
    return;
  }
  const config = configOf(node);
  if (node.type === "agent") validateAgent(nodeID, config, issues, context);
  if (node.type === "tool") validateTool(nodeID, config, issues);
  if (node.type === "code") validateCode(nodeID, config, issues);
  if (node.type === "if_else") validateIfElse(nodeID, config, issues, context);
  if (node.type === "variable_aggregator") validateAggregator(nodeID, config, issues, context);
  if (node.type === "assigner") validateAssigner(nodeID, config, issues, context);
  if (node.type === "parameter_extractor") validateParameterExtractor(nodeID, config, issues);
  if (node.type === "end") validateEnd(nodeID, config, issues, context);
}

function validateTool(nodeID, config, issues) {
  if (!config) {
    addIssue(issues, "config.tool.required", nodeID);
    return;
  }
  if (!String(config.skill_id ?? "").trim() || !String(config.tool_name ?? "").trim()) {
    addIssue(issues, "config.tool.selection", nodeID);
  }
  const timeout = Number(config.timeout_ms ?? 30000);
  if (!Number.isInteger(timeout) || timeout < 1 || timeout > 120000) {
    addIssue(issues, "config.tool.timeout", nodeID);
  }
  const seen = new Set();
  for (const input of config.inputs ?? []) {
    const name = String(input?.name ?? "").trim();
    const constant = String(input?.source ?? "variable") === "constant";
    if (!name || (!constant && (!Array.isArray(input?.selector) || input.selector.length === 0))) {
      addIssue(issues, "config.tool.input", nodeID);
    } else if (seen.has(name)) {
      addIssue(issues, "config.tool.duplicateInput", nodeID, { name });
    }
    if (name) seen.add(name);
  }
}

function validateParameterExtractor(nodeID, config, issues) {
  if (!config) {
    addIssue(issues, "config.paramExtr.required", nodeID);
    return;
  }
  if (!String(config.provider ?? "").trim() || !String(config.model_id ?? "").trim()) {
    addIssue(issues, "config.paramExtr.model", nodeID);
  }
  if (!String(config.instruction ?? "").trim()) {
    addIssue(issues, "config.paramExtr.instruction", nodeID);
  }
  const params = Array.isArray(config.parameters) ? config.parameters : [];
  if (params.length === 0) {
    addIssue(issues, "config.paramExtr.empty", nodeID);
    return;
  }
  const seen = new Set();
  for (const param of params) {
    const name = String(param?.name ?? "").trim();
    const validName = /^[a-zA-Z_][a-zA-Z0-9_]*$/.test(name);
    const validType = ["string", "number", "boolean", "array", "object"].includes(param?.type);
    if (!validName || !validType) {
      addIssue(issues, "config.paramExtr.param", nodeID);
    } else if (seen.has(name)) {
      addIssue(issues, "config.paramExtr.duplicate", nodeID, { name });
    }
    if (name) seen.add(name);
  }
}

function validateAssigner(nodeID, config, issues, context) {
  const assignments = Array.isArray(config?.assignments) ? config.assignments : [];
  if (assignments.length === 0) {
    addIssue(issues, "config.assigner.empty", nodeID);
    return;
  }
  const declared = context.declaredChatVars instanceof Set ? context.declaredChatVars : null;
  const upstream = Array.isArray(context.edges) ? upstreamNodeIDs(context.edges, nodeID) : null;
  for (const assignment of assignments) {
    const name = String(assignment?.variable ?? "").trim();
    const selector = assignment?.selector;
    const root = selector?.[0];
    const visible = root === "sys" || root === "chat" || !upstream || upstream.has(root);
    if (!name || !Array.isArray(selector) || selector.length < 2 || !visible) {
      addIssue(issues, "config.assigner.assignment", nodeID);
    } else if (declared && !declared.has(name)) {
      addIssue(issues, "config.assigner.undeclared", nodeID, { name });
    }
  }
}

function validateAggregator(nodeID, config, issues, context) {
  const variables = Array.isArray(config?.variables) ? config.variables : [];
  if (variables.length === 0) {
    addIssue(issues, "config.aggregator.empty", nodeID);
    return;
  }
  const upstream = Array.isArray(context.edges) ? upstreamNodeIDs(context.edges, nodeID) : null;
  for (const selector of variables) {
    const root = selector?.[0];
    const visible = root === "sys" || !upstream || upstream.has(root);
    if (!Array.isArray(selector) || selector.length < 2 || !visible) {
      addIssue(issues, "config.aggregator.selector", nodeID);
    }
  }
}

function validateEnd(nodeID, config, issues, context) {
  const outputs = Array.isArray(config?.outputs) ? config.outputs : [];
  const seen = new Set();
  const upstream = Array.isArray(context.edges) ? upstreamNodeIDs(context.edges, nodeID) : null;
  for (const output of outputs) {
    const name = String(output?.name ?? "").trim();
    const selector = output?.selector;
    const root = selector?.[0];
    const visible = root === "sys" || !upstream || upstream.has(root);
    if (!name || !Array.isArray(selector) || selector.length < 2 || !visible) {
      addIssue(issues, "config.end.output", nodeID);
    } else if (seen.has(name)) {
      addIssue(issues, "config.end.duplicate", nodeID, { name });
    }
    if (name) seen.add(name);
  }
}

function validateAgent(nodeID, config, issues, context) {
  if (!config) {
    addIssue(issues, "config.agent.required", nodeID);
    return;
  }
  if (!String(config.provider ?? "").trim()) addIssue(issues, "config.agent.provider", nodeID);
  if (!String(config.model_id ?? config.model ?? "").trim()) addIssue(issues, "config.agent.model", nodeID);
  if (!Number.isFinite(Number(config.temperature)) || Number(config.temperature) < 0) {
    addIssue(issues, "config.agent.temperature", nodeID);
  }
  if (context.nested && config.hitl) addIssue(issues, "config.agent.nestedHitl", nodeID);
  const providers = context.modelProviders ?? [];
  if (!providers.length) return;
  const provider = providers.find((candidate) => candidate.id === config.provider);
  if (!provider) {
    addIssue(issues, "config.agent.unknownProvider", nodeID, { provider: config.provider ?? "—" });
    return;
  }
  if (provider.configured === false) addIssue(issues, "config.agent.credentials", nodeID, { provider: provider.label ?? provider.id });
  const modelID = config.model_id ?? config.model;
  const model = (provider.models ?? []).find((candidate) => candidate.id === modelID);
  if (modelID && !model) addIssue(issues, "config.agent.unknownModel", nodeID, { model: modelID });
  const temperature = model?.parameters?.temperature;
  if (temperature?.supported && Number.isFinite(Number(config.temperature))) {
    const value = Number(config.temperature);
    if (value < Number(temperature.min ?? 0) || value > Number(temperature.max ?? 2)) {
      addIssue(issues, "config.agent.temperatureRange", nodeID, {
        min: temperature.min ?? 0,
        max: temperature.max ?? 2,
      });
    }
  }
}

function validateCode(nodeID, config, issues) {
  if (!config) {
    addIssue(issues, "config.code.required", nodeID);
    return;
  }
  if (!["javascript", "nodejs"].includes(config.language ?? "javascript")) {
    addIssue(issues, "config.code.language", nodeID);
  }
  if (!String(config.code ?? "").trim()) {
    addIssue(issues, "config.code.empty", nodeID);
  } else {
    try {
      new Function(String(config.code));
    } catch {
      addIssue(issues, "config.code.syntax", nodeID);
    }
  }
  const timeout = Number(config.timeout_ms ?? 5000);
  if (!Number.isInteger(timeout) || timeout < 1 || timeout > 30000) addIssue(issues, "config.code.timeout", nodeID);
  const inputNames = new Set();
  for (const input of config.inputs ?? []) {
    const name = String(input.name ?? "").trim();
    if (!name || !Array.isArray(input.selector) || input.selector.length === 0) {
      addIssue(issues, "config.code.input", nodeID);
    }
    if (name && inputNames.has(name)) addIssue(issues, "config.code.duplicateInput", nodeID, { name });
    if (name) inputNames.add(name);
  }
  for (const [name, schema] of Object.entries(config.outputs ?? {})) {
    if (!name.trim()) addIssue(issues, "config.code.outputName", nodeID);
    validateValueSchema(schema, issues, nodeID, name, 0);
  }
}

function validateValueSchema(schema, issues, nodeID, name, depth) {
  if (depth > 32) {
    addIssue(issues, "config.code.schemaDepth", nodeID, { name });
    return;
  }
  if (!schema || !VALUE_TYPES.has(schema.type)) {
    addIssue(issues, "config.code.outputType", nodeID, { name });
    return;
  }
  if (schema.type === "list" && schema.items) validateValueSchema(schema.items, issues, nodeID, name, depth + 1);
  for (const child of Object.values(schema.properties ?? {})) validateValueSchema(child, issues, nodeID, name, depth + 1);
}

function validateIfElse(nodeID, config, issues, context = {}) {
  if (!config || !Array.isArray(config.cases) || config.cases.length === 0) {
    addIssue(issues, "config.ifElse.cases", nodeID);
    return;
  }
  const elseID = String(config.else_case_id ?? "else").trim();
  if (!elseID) addIssue(issues, "config.ifElse.elseId", nodeID);
  const ids = new Set(elseID ? [elseID] : []);
  for (const conditionCase of config.cases) {
    const caseID = String(conditionCase.id ?? "").trim();
    if (!caseID || ids.has(caseID)) addIssue(issues, "config.ifElse.caseId", nodeID);
    if (caseID) ids.add(caseID);
    if (!["and", "or"].includes(conditionCase.logical_operator ?? "and")) {
      addIssue(issues, "config.ifElse.logical", nodeID, { case: caseID || "—" });
    }
    if (!Array.isArray(conditionCase.conditions) || conditionCase.conditions.length === 0) {
      addIssue(issues, "config.ifElse.condition", nodeID, { case: caseID || "—" });
      continue;
    }
    for (const condition of conditionCase.conditions) {
      const operator = canonicalizeConditionOperator(condition.operator);
      const hasValueSelector = Array.isArray(condition.value_selector) && condition.value_selector.length > 0;
      const hasLiteral = Object.prototype.hasOwnProperty.call(condition, "value") && condition.value !== undefined;
      const selectorRoot = condition.selector?.[0];
      const upstream = Array.isArray(context.edges) ? upstreamNodeIDs(context.edges, nodeID) : null;
      const selectorVisible = selectorRoot === "sys" || !upstream || upstream.has(selectorRoot);
      const valueRoot = condition.value_selector?.[0];
      const valueVisible = !valueRoot || valueRoot === "sys" || !upstream || upstream.has(valueRoot);
      if (!Array.isArray(condition.selector) || condition.selector.length === 0 ||
          !isSupportedConditionOperator(operator) ||
          !selectorVisible || !valueVisible ||
          (conditionOperatorNeedsValue(operator) && !hasValueSelector && !hasLiteral)) {
        addIssue(issues, "config.ifElse.condition", nodeID, { case: caseID || "—" });
      }
    }
  }
  if (config.loop?.enabled) {
    const continueCase = String(config.loop.continue_case_id ?? "").trim();
    const maximum = Number(config.loop.max_iterations ?? 10);
    if (!ids.has(continueCase) || !Number.isInteger(maximum) || maximum < 1 || maximum > 100) {
      addIssue(issues, "config.ifElse.loop", nodeID);
    }
  }
}

function isLoopBackEdge(source, edge) {
  return source?.type === "if_else" && Boolean(source.config?.loop?.enabled)
    && String(source.config.loop.continue_case_id ?? "") === String(edge.sourceHandle ?? "");
}

function validateHITLPlacement(nodes, edges, issues) {
  const hitlNodes = nodes.filter((node) => node.type === "agent" && Boolean(configOf(node)?.hitl));
  if (!hitlNodes.length) return;
  const normalizedEdges = edges.map((edge) => ({ source: edge.source ?? edge.from, target: edge.target ?? edge.to }));
  const successors = adjacency(normalizedEdges, "source", "target");
  const closures = new Map(nodes.map((node) => [node.id, traverse(node.id, successors)]));
  const branchContexts = buildBranchContexts(nodes, edges);
  for (const node of hitlNodes) {
    const conflict = nodes.find(
      (other) =>
        other.id !== node.id
        && !closures.get(node.id)?.has(other.id)
        && !closures.get(other.id)?.has(node.id)
        && !areBranchesMutuallyExclusive(branchContexts.get(node.id), branchContexts.get(other.id)),
    );
    if (conflict) addIssue(issues, "graph.hitlParallel", node.id, { node: conflict.id });
  }
}

function buildBranchContexts(nodes, edges) {
  const nodeByID = new Map(nodes.map((node) => [node.id, node]));
  const normalizedEdges = edges
    .map((edge, index) => ({
      id: edge.id ?? `edge-${index}`,
      source: edge.source ?? edge.from,
      target: edge.target ?? edge.to,
      sourceHandle: String(edge.sourceHandle ?? edge.source_handle ?? ""),
    }))
    .filter((edge) => edge.source && edge.target && nodeByID.has(edge.source) && nodeByID.has(edge.target));
  const successors = adjacency(normalizedEdges, "source", "target");
  const indegree = new Map(nodes.map((node) => [node.id, 0]));
  for (const edge of normalizedEdges) {
    indegree.set(edge.target, (indegree.get(edge.target) ?? 0) + 1);
  }
  const contexts = new Map(nodes.map((node) => [node.id, new Set()]));
  const trigger = nodes.find((node) => node.type === "trigger");
  if (trigger) contexts.get(trigger.id)?.add(serializeBranchContext({}));
  const queue = nodes.filter((node) => (indegree.get(node.id) ?? 0) === 0).map((node) => node.id);
  while (queue.length) {
    const current = queue.shift();
    const currentNode = nodeByID.get(current);
    const currentContexts = contexts.get(current);
    if (!currentNode || !currentContexts || currentContexts.size === 0) continue;
    for (const next of successors.get(current) ?? []) {
      const edge = normalizedEdges.find((candidate) => candidate.source === current && candidate.target === next);
      if (!edge) continue;
      const nextContexts = contexts.get(next);
      for (const signature of currentContexts) {
        const context = parseBranchContext(signature);
        if (currentNode.type === "if_else" && edge.sourceHandle) {
          context[currentNode.id] = edge.sourceHandle;
        }
        nextContexts.add(serializeBranchContext(context));
      }
      indegree.set(next, (indegree.get(next) ?? 0) - 1);
      if (indegree.get(next) === 0) queue.push(next);
    }
  }
  return contexts;
}

function areBranchesMutuallyExclusive(contextsA, contextsB) {
  if (!contextsA?.size || !contextsB?.size) return false;
  for (const signatureA of contextsA) {
    const contextA = parseBranchContext(signatureA);
    for (const signatureB of contextsB) {
      const contextB = parseBranchContext(signatureB);
      if (!branchContextHasConflict(contextA, contextB)) return false;
    }
  }
  return true;
}

function branchContextHasConflict(contextA, contextB) {
  const keys = new Set([...Object.keys(contextA), ...Object.keys(contextB)]);
  for (const key of keys) {
    if (contextA[key] && contextB[key] && contextA[key] !== contextB[key]) return true;
  }
  return false;
}

function serializeBranchContext(context) {
  return JSON.stringify(Object.keys(context).sort().map((key) => [key, context[key]]));
}

function parseBranchContext(signature) {
  const context = {};
  if (!signature) return context;
  try {
    for (const [key, value] of JSON.parse(signature)) context[key] = value;
  } catch {
    return context;
  }
  return context;
}

function configOf(node) {
  if (node.config) return node.config;
  if (node.type === "agent") return node.agent_config ?? node.config;
  if (node.type === "tool") return node.tool_config;
  if (node.type === "code") return node.code_config;
  if (node.type === "if_else") return node.if_else_config;
  if (node.type === "variable_aggregator") return node.aggregator_config;
  if (node.type === "assigner") return node.assigner_config;
  if (node.type === "parameter_extractor") return node.parameter_extractor_config;
  if (node.type === "end") return node.end_config;
  return {};
}

function findCycleNodes(nodeByID, edges) {
  const successors = adjacency(edges, "source", "target");
  const colors = new Map();
  const stack = [];
  const cycleNodes = new Set();
  const visit = (nodeID) => {
    colors.set(nodeID, 1);
    stack.push(nodeID);
    for (const next of successors.get(nodeID) ?? []) {
      if (!nodeByID.has(next)) continue;
      if (!colors.has(next)) visit(next);
      else if (colors.get(next) === 1) {
        const start = stack.lastIndexOf(next);
        for (const id of stack.slice(start)) cycleNodes.add(id);
      }
    }
    stack.pop();
    colors.set(nodeID, 2);
  };
  for (const nodeID of nodeByID.keys()) if (!colors.has(nodeID)) visit(nodeID);
  return cycleNodes;
}

function adjacency(edges, fromKey, toKey) {
  const result = new Map();
  for (const edge of edges) {
    if (!edge[fromKey] || !edge[toKey]) continue;
    if (!result.has(edge[fromKey])) result.set(edge[fromKey], []);
    result.get(edge[fromKey]).push(edge[toKey]);
  }
  return result;
}

function traverse(start, graph) {
  const visited = new Set();
  if (!start) return visited;
  const pending = [start];
  while (pending.length) {
    const current = pending.pop();
    if (visited.has(current)) continue;
    visited.add(current);
    pending.push(...(graph.get(current) ?? []));
  }
  return visited;
}

function addIssue(issues, code, nodeId = "", values = {}, edgeId = "") {
  const key = `${code}\u0000${nodeId}\u0000${edgeId}\u0000${JSON.stringify(values)}`;
  if (issues.some((issue) => issue.key === key)) return;
  issues.push({ key, code, nodeId, edgeId, values });
}

function buildResult(issues) {
  const byNode = new Map();
  for (const issue of issues) {
    if (!issue.nodeId) continue;
    if (!byNode.has(issue.nodeId)) byNode.set(issue.nodeId, []);
    byNode.get(issue.nodeId).push(issue);
  }
  return { valid: issues.length === 0, issues, byNode };
}
