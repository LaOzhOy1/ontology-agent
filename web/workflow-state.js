import { defaultModelID, defaultProviderID, reconcileAgentModelConfig } from "./model-providers.js";
import { normalizeViewport } from "./canvas-viewport.js";
import { canonicalizeConditionOperator } from "./if-else-config.js";
import { normalizeOntologyBinding } from "./ontology-binding.js";
import { toDslGroup } from "./workflow-groups.js";

export function normalizeAgentConfig(config) {
  const normalized = {
    provider: config.provider ?? defaultProviderID(),
    model_id: config.model_id ?? "",
    system_prompt: config.system_prompt ?? "",
    temperature: typeof config.temperature === "number" ? config.temperature : 0.3,
    parameters: normalizeNumericMap(config.parameters),
    input_mappings: normalizeInputMappings(config.input_mappings),
    structured_output: normalizeStructuredOutput(config.structured_output),
    skill_ids: Array.isArray(config.skill_ids) ? config.skill_ids : [],
    mcp_server_ids: Array.isArray(config.mcp_server_ids) ? config.mcp_server_ids : [],
    mcp_tool_whitelist: Array.isArray(config.mcp_tool_whitelist) ? config.mcp_tool_whitelist.map(String).filter(Boolean) : [],
    hitl: Boolean(config.hitl),
    enable_todo_list: Boolean(config.enable_todo_list),
    memory_config: { configured: config.memory_config?.configured === true, enabled: Boolean(config.memory_config?.enabled), window_size: Number.isInteger(config.memory_config?.window_size) ? config.memory_config.window_size : 6 },
    retry_config: { enabled: Boolean(config.retry_config?.enabled), max_retries: Number.isInteger(config.retry_config?.max_retries) ? config.retry_config.max_retries : 0, retry_interval_ms: Number.isInteger(config.retry_config?.retry_interval_ms) ? config.retry_config.retry_interval_ms : 300 },
    max_tool_rounds: Number.isInteger(config.max_tool_rounds) ? config.max_tool_rounds : 0,
  };
  return reconcileAgentModelConfig(normalized);
}

export function normalizeCodeConfig(config = {}) {
  return {
    language: config.language === "nodejs" ? "nodejs" : "javascript",
    code: typeof config.code === "string" ? config.code : "function main(inputs) {\n  return { result: inputs.input };\n}",
    inputs: Array.isArray(config.inputs)
      ? config.inputs.map((binding) => ({ name: String(binding.name ?? ""), selector: normalizeSelector(binding.selector) }))
      : [],
    outputs: config.outputs && typeof config.outputs === "object" ? config.outputs : { result: { type: "any" } },
    result_variable: String(config.result_variable ?? "result"),
    timeout_ms: Number.isFinite(config.timeout_ms) ? config.timeout_ms : 5000,
  };
}

export function normalizeToolConfig(config = {}) {
  return {
    skill_id: String(config.skill_id ?? ""),
    tool_name: String(config.tool_name ?? ""),
    inputs: normalizeInputMappings(config.inputs),
    timeout_ms: Number.isFinite(config.timeout_ms) ? config.timeout_ms : 30000,
  };
}

export function normalizeIfElseConfig(config = {}) {
  return {
    cases: Array.isArray(config.cases)
      ? config.cases.map((conditionCase, index) => ({
          id: String(conditionCase.id ?? conditionCase.case_id ?? `case_${index + 1}`),
          logical_operator: conditionCase.logical_operator === "or" ? "or" : "and",
          conditions: Array.isArray(conditionCase.conditions)
            ? conditionCase.conditions.map((condition) => ({
                selector: normalizeSelector(condition.selector ?? condition.variable_selector),
                operator: canonicalizeConditionOperator(condition.operator ?? condition.comparison_operator ?? "is"),
                ...(Array.isArray(condition.value_selector) && condition.value_selector.length > 0
                  ? { value_selector: normalizeSelector(condition.value_selector) }
                  : (condition.value !== undefined ? { value: condition.value } : {})),
              }))
            : [],
        }))
      : [],
    else_case_id: String(config.else_case_id ?? "else"),
    loop: {
      enabled: Boolean(config.loop?.enabled),
      continue_case_id: String(config.loop?.continue_case_id ?? ""),
      max_iterations: Number.isInteger(config.loop?.max_iterations) ? config.loop.max_iterations : 10,
    },
  };
}

export function normalizeAggregatorConfig(config = {}) {
  return {
    variables: Array.isArray(config.variables) ? config.variables.map((selector) => normalizeSelector(selector)) : [],
    output_type: typeof config.output_type === "string" ? config.output_type : "any",
  };
}

export function normalizeEndConfig(config = {}) {
  return {
    outputs: Array.isArray(config.outputs)
      ? config.outputs.map((item) => ({
          name: typeof item.name === "string" ? item.name : "",
          selector: normalizeSelector(item.selector),
        }))
      : [],
    chat_display: {
      think: Boolean(config.chat_display?.think),
      todolist: Boolean(config.chat_display?.todolist),
    },
  };
}

export function normalizeNodeConfig(node) {
  if (node.type === "trigger") return normalizeTriggerConfig(node.trigger_config ?? node.config ?? {});
  if (node.type === "agent") return normalizeAgentConfig(node.agent_config ?? node.config ?? {});
  if (node.type === "tool") return normalizeToolConfig(node.tool_config ?? node.config ?? {});
  if (node.type === "code") return normalizeCodeConfig(node.code_config ?? node.config ?? {});
  if (node.type === "if_else") return normalizeIfElseConfig(node.if_else_config ?? node.config ?? {});
  if (node.type === "variable_aggregator") return normalizeAggregatorConfig(node.aggregator_config ?? node.config ?? {});
  if (node.type === "assigner") return normalizeAssignerConfig(node.assigner_config ?? node.config ?? {});
  if (node.type === "parameter_extractor") return normalizeParameterExtractorConfig(node.parameter_extractor_config ?? node.config ?? {});
  if (node.type === "end") return normalizeEndConfig(node.end_config ?? node.config ?? {});
  return {};
}

export function normalizeParameterExtractorConfig(config = {}) {
  return {
    provider: config.provider ?? defaultProviderID(),
    model_id: config.model_id ?? "",
    temperature: typeof config.temperature === "number" ? config.temperature : 0,
    instruction: typeof config.instruction === "string" ? config.instruction : "",
    query_selector: normalizeSelector(config.query_selector ?? ["sys", "input"]),
    parameters: Array.isArray(config.parameters)
      ? config.parameters.map((item) => ({
          name: typeof item.name === "string" ? item.name : "",
          type: ["string", "number", "boolean", "array", "object"].includes(item.type) ? item.type : "string",
          required: Boolean(item.required),
          description: typeof item.description === "string" ? item.description : "",
          ...(Array.isArray(item.enum) && item.enum.length
            ? { enum: item.enum.map((value) => String(value)).filter(Boolean) }
            : {}),
        }))
      : [],
  };
}

export function normalizeAssignerConfig(config = {}) {
  return {
    assignments: Array.isArray(config.assignments)
      ? config.assignments.map((item) => ({
          variable: typeof item.variable === "string" ? item.variable : "",
          selector: normalizeSelector(item.selector),
        }))
      : [],
  };
}

export function normalizeTriggerConfig(config = {}) {
  return {
    input_variable: String(config.input_variable ?? "#query").trim() || "#query",
    input_type: ["string", "number", "boolean", "map", "list"].includes(config.input_type)
      ? config.input_type
      : "string",
  };
}

export function layeredLayout(nodes, edges) {
  const successors = new Map(nodes.map((node) => [node.id, []]));
  const indegree = new Map(nodes.map((node) => [node.id, 0]));
  for (const edge of edges) {
    if (successors.has(edge.source)) successors.get(edge.source).push(edge.target);
    indegree.set(edge.target, (indegree.get(edge.target) ?? 0) + 1);
  }
  const depth = new Map(nodes.map((node) => [node.id, 0]));
  const queue = nodes.filter((node) => (indegree.get(node.id) ?? 0) === 0).map((node) => node.id);
  const remaining = new Map(indegree);
  while (queue.length) {
    const current = queue.shift();
    for (const next of successors.get(current) ?? []) {
      depth.set(next, Math.max(depth.get(next) ?? 0, (depth.get(current) ?? 0) + 1));
      remaining.set(next, (remaining.get(next) ?? 0) - 1);
      if (remaining.get(next) === 0) queue.push(next);
    }
  }
  const perLayer = new Map();
  const positions = {};
  for (const node of nodes) {
    const layer = depth.get(node.id) ?? 0;
    const row = perLayer.get(layer) ?? 0;
    perLayer.set(layer, row + 1);
    positions[node.id] = { x: 60 + layer * 250, y: 60 + row * 150 };
  }
  return positions;
}

export function draftPayload(state) {
  return {
    agent_id: state.agentId,
    agent_name: state.agentName,
    session_id: state.sessionId,
    dsl: {
      id: state.agentId,
      execution: { failure_strategy: state.failureStrategy ?? "fail_fast" },
      viewport: normalizeViewport(state.viewport),
      ...(state.semanticBundleRef ? { semantic_bundle_ref: normalizeSemanticBundleRef(state.semanticBundleRef) } : {}),
      ...(state.ontologyRef ? { ontology_ref: normalizeOntologyRef(state.ontologyRef) } : {}),
      ...(normalizeOntologyBinding(state.ontologyBinding) ? { ontology_binding: normalizeOntologyBinding(state.ontologyBinding) } : {}),
      ...(normalizeFundaryPipeline(state.fundaryPipeline) ? { fundary_pipeline: normalizeFundaryPipeline(state.fundaryPipeline) } : {}),
      ...(state.ontologyFile ? { ontology_file: normalizeTTLFile(state.ontologyFile) } : {}),
      ...(state.mappingFile ? { mapping_file: normalizeTTLFile(state.mappingFile) } : {}),
      ...((state.chatVariables ?? []).length ? { chat_variables: normalizeChatVariables(state.chatVariables) } : {}),
      ...((state.groups ?? []).length ? { groups: state.groups.map(toDslGroup) } : {}),
      nodes: state.nodes.map(toDslNode),
      edges: state.edges.map((edge) => ({
        from: edge.source,
        to: edge.target,
        ...(edge.sourceHandle ? { source_handle: edge.sourceHandle } : {}),
      })),
    },
  };
}

function normalizeSemanticBundleRef(reference = {}) {
  return {
    bundle_id: String(reference.bundle_id ?? "").trim(),
    version: String(reference.version ?? "").trim(),
  };
}

function normalizeOntologyRef(reference = {}) {
  return {
    namespace: String(reference.namespace ?? "default").trim() || "default",
    ontology_id: String(reference.ontology_id ?? "").trim(),
    version: String(reference.version ?? "1").trim() || "1",
  };
}

function normalizeFundaryPipeline(binding) {
  const pipelineID = String(binding?.pipeline_id ?? "").trim();
  if (!pipelineID) return null;
  const schemaID = String(binding?.schema_id ?? "").trim();
  return {
    pipeline_id: pipelineID,
    ...(schemaID ? { schema_id: schemaID } : {}),
  };
}

export function toDslNode(node) {
  const result = {
    id: node.id,
    type: node.type,
    position: { x: Math.round(node.x), y: Math.round(node.y) },
  };
  if (node.type === "agent") {
    const config = {
      provider: node.config.provider,
      model_id: node.config.model_id,
      system_prompt: node.config.system_prompt,
      temperature: node.config.temperature,
      skill_ids: node.config.skill_ids ?? [],
    };
    if (node.config.parameters && Object.keys(node.config.parameters).length) config.parameters = structuredClone(node.config.parameters);
    if ((node.config.input_mappings ?? []).length) config.input_mappings = structuredClone(node.config.input_mappings);
    if (node.config.structured_output?.enabled) config.structured_output = structuredClone(node.config.structured_output);
    if ((node.config.mcp_server_ids ?? []).length) config.mcp_server_ids = node.config.mcp_server_ids;
    if ((node.config.mcp_tool_whitelist ?? []).length) config.mcp_tool_whitelist = node.config.mcp_tool_whitelist;
    if (node.config.hitl) config.hitl = true;
    if (node.config.memory_config?.configured) {
      config.memory_config = {
        configured: true,
        enabled: Boolean(node.config.memory_config.enabled),
        window_size: Number.isInteger(node.config.memory_config.window_size) ? node.config.memory_config.window_size : 6,
      };
    }
    if (node.config.enable_todo_list) config.enable_todo_list = true;
    result.agent_config = config;
  } else if (node.type === "tool") {
    result.tool_config = structuredClone(node.config);
  } else if (node.type === "trigger") {
    result.trigger_config = structuredClone(node.config);
  } else if (node.type === "code") {
    result.code_config = structuredClone(node.config);
  } else if (node.type === "if_else") {
    result.if_else_config = structuredClone(node.config);
  } else if (node.type === "variable_aggregator") {
    result.aggregator_config = structuredClone(node.config);
  } else if (node.type === "assigner") {
    result.assigner_config = structuredClone(node.config);
  } else if (node.type === "parameter_extractor") {
    result.parameter_extractor_config = structuredClone(node.config);
  } else if (node.type === "end") {
    const endConfig = structuredClone(node.config ?? {});
    // chat_display is written only when at least one extra is opted in.
    if (endConfig.chat_display?.think || endConfig.chat_display?.todolist) {
      endConfig.chat_display = {
        think: Boolean(endConfig.chat_display.think),
        todolist: Boolean(endConfig.chat_display.todolist),
      };
    } else {
      delete endConfig.chat_display;
    }
    if ((endConfig.outputs ?? []).length || endConfig.chat_display) result.end_config = endConfig;
  }
  return result;
}

export async function contentHash(value) {
  const stable = stableStringify(value);
  if (window.crypto?.subtle) {
    const bytes = new TextEncoder().encode(stable);
    const digest = await crypto.subtle.digest("SHA-256", bytes);
    return [...new Uint8Array(digest)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
  }
  let hash = 0;
  for (let index = 0; index < stable.length; index += 1) hash = (hash * 31 + stable.charCodeAt(index)) >>> 0;
  return hash.toString(16);
}

export function normalizeState(nextState) {
  if (!nextState.agentId || nextState.agentId === "demo") nextState.agentId = "default-data-query-agent";
  if (!("sessionId" in nextState)) nextState.sessionId = "session-a";
  if (!("debugInput" in nextState)) nextState.debugInput = "hello";
  if (!("failureStrategy" in nextState)) nextState.failureStrategy = "fail_fast";
  if (!("semanticBundleRef" in nextState)) nextState.semanticBundleRef = null;
  nextState.fundaryPipeline = normalizeFundaryPipeline(nextState.fundaryPipeline);
  nextState.ontologyBinding = normalizeOntologyBinding(nextState.ontologyBinding);
  nextState.ontologyFile = normalizeTTLFile(nextState.ontologyFile);
  nextState.mappingFile = normalizeTTLFile(nextState.mappingFile);
  nextState.chatVariables = normalizeChatVariables(nextState.chatVariables);
  nextState.viewport = normalizeViewport(nextState.viewport);
  for (const node of nextState.nodes ?? []) {
    node.config = normalizeNodeConfig(node);
    if (node.type === "agent") {
      if (node.config.provider === "claude") node.config.provider = "anthropic";
      if (!node.config.provider) node.config.provider = defaultProviderID();
      if (!node.config.model_id && node.config.model) node.config.model_id = node.config.model;
      if (!node.config.model_id) node.config.model_id = defaultModelID(node.config.provider);
      delete node.config.model;
    }
  }
}

function normalizeTTLFile(file) {
  if (!file || typeof file !== "object") return null;
  return {
    file_name: String(file.file_name ?? ""),
    content: String(file.content ?? ""),
    media_type: String(file.media_type ?? "text/turtle"),
    sha256: String(file.sha256 ?? ""),
  };
}

export function normalizeChatVariables(value) {
  if (!Array.isArray(value)) return [];
  return value
    .map((item) => ({
      name: typeof item?.name === "string" ? item.name.trim() : "",
      type: ["text", "number", "boolean", "any"].includes(item?.type) ? item.type : "text",
      ...(item?.default !== undefined ? { default: item.default } : {}),
    }))
    .filter((item) => item.name);
}

function normalizeSelector(selector) {
  return Array.isArray(selector) ? selector.map((segment) => String(segment)).filter(Boolean) : [];
}

function normalizeNumericMap(value) {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  return Object.fromEntries(
    Object.entries(value)
      .filter(([, number]) => typeof number === "number" && Number.isFinite(number))
      .map(([key, number]) => [String(key), number]),
  );
}

function normalizeInputMappings(mappings) {
  if (!Array.isArray(mappings)) return [];
  return mappings.map((mapping) => {
    const source = mapping?.source === "constant" ? "constant" : "variable";
    const normalized = {
      name: String(mapping?.name ?? ""),
      source,
    };
    if (source === "constant") {
      normalized.value = structuredClone(mapping?.value);
    } else {
      normalized.selector = normalizeSelector(mapping?.selector);
    }
    return normalized;
  });
}

const VALUE_SCHEMA_TYPES = ["any", "null", "boolean", "number", "string", "list", "map"];

function normalizeStructuredOutput(value) {
  return {
    enabled: Boolean(value?.enabled),
    schema: normalizeValueSchema(value?.schema, 0),
  };
}

function normalizeValueSchema(schema, depth) {
  if (depth >= 8 || !schema || typeof schema !== "object") return { type: "map", properties: {} };
  const type = VALUE_SCHEMA_TYPES.includes(schema.type) ? schema.type : "map";
  const result = { type };
  if (type === "list") {
    result.items = normalizeValueSchema(schema.items, depth + 1);
  } else if (type === "map") {
    result.properties = {};
    for (const [name, child] of Object.entries(schema.properties ?? {})) {
      if (name) result.properties[name] = normalizeValueSchema(child, depth + 1);
    }
  }
  return result;
}

function stableStringify(value) {
  if (Array.isArray(value)) return `[${value.map(stableStringify).join(",")}]`;
  if (value && typeof value === "object") {
    return `{${Object.keys(value)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${stableStringify(value[key])}`)
      .join(",")}}`;
  }
  return JSON.stringify(value);
}
