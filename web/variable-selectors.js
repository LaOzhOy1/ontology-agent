// Variable selectors are shared by Code, If/Else, For, and future workflow nodes.
export function normalizeSelector(value) {
  if (Array.isArray(value)) return value.map((segment) => String(segment).trim()).filter(Boolean);
  return parseSelector(value);
}

export function parseSelector(value) {
  const text = String(value ?? "").trim();
  if (!text) return [];
  if (text.startsWith("[")) {
    try {
      const parsed = JSON.parse(text);
      if (Array.isArray(parsed)) return normalizeSelector(parsed);
    } catch {
      return [];
    }
  }
  return text.split(".").map((segment) => segment.trim()).filter(Boolean);
}

export function formatSelector(selector) {
  return normalizeSelector(selector).join(".");
}

// nodeOutputSuggestions returns the variables one node exposes for downstream
// reference. It is the single source of truth for both the variable picker and
// the read-only "outputs" section shown in each node's inspector, so explicit
// (code.outputs, agent.output_mappings) and implicit (agent.text, if_else
// result, aggregator.output, assigner.assigned_count) outputs stay in sync.
export function nodeOutputSuggestions(node) {
  if (!node?.id) return [];
  const suggestions = [];
  if (node.type === "trigger") {
    suggestions.push({ selector: [node.id], type: "any" });
  } else if (node.type === "code") {
    const outputs = node.config?.outputs ?? {};
    for (const [name, schema] of Object.entries(outputs)) appendSchemaSuggestions(suggestions, [node.id, name], schema);
  } else if (node.type === "if_else") {
    suggestions.push({ selector: [node.id, "result"], type: "boolean" });
    suggestions.push({ selector: [node.id, "selected_case_id"], type: "string" });
  } else if (node.type === "variable_aggregator") {
    suggestions.push({ selector: [node.id, "output"], type: node.config?.output_type ?? "any" });
  } else if (node.type === "assigner") {
    suggestions.push({ selector: [node.id, "assigned_count"], type: "number" });
  } else if (node.type === "parameter_extractor") {
    for (const param of node.config?.parameters ?? []) {
      if (param?.name) suggestions.push({ selector: [node.id, param.name], type: param.type ?? "string" });
    }
    suggestions.push({ selector: [node.id, "__is_success"], type: "number" });
    suggestions.push({ selector: [node.id, "__reason"], type: "string" });
  } else if (node.type === "agent") {
    const outputMappings = node.config?.output_mappings ?? [];
    if (outputMappings.length) {
      for (const mapping of outputMappings) {
        if (!mapping?.name) continue;
        suggestions.push({ selector: [node.id, mapping.name], type: parserValueType(mapping.parser) });
      }
    } else {
      // Default agent output is portai-aligned: text + finish_reason (+ think).
      suggestions.push({ selector: [node.id, "text"], type: "string" });
      suggestions.push({ selector: [node.id, "finish_reason"], type: "string" });
      suggestions.push({ selector: [node.id, "think"], type: "string" });
    }
  } else if (node.type !== "end") {
    suggestions.push({ selector: [node.id], type: "any" });
  }
  return suggestions;
}

export function variableSuggestions(nodes, currentNodeId = "", edges = null, chatVariables = null) {
  const suggestions = [{ selector: ["sys", "input"], type: "any" }];
  for (const variable of Array.isArray(chatVariables) ? chatVariables : []) {
    if (variable?.name) suggestions.push({ selector: ["chat", variable.name], type: variable.type ?? "any" });
  }
  const upstream = Array.isArray(edges) ? upstreamNodeIDs(edges, currentNodeId) : null;
  for (const node of nodes ?? []) {
    if (!node?.id || node.id === currentNodeId) continue;
    if (upstream && !upstream.has(node.id)) continue;
    suggestions.push(...nodeOutputSuggestions(node));
  }
  return suggestions;
}

function parserValueType(parser) {
  switch (parser) {
    case "number": return "number";
    case "boolean": return "boolean";
    case "null": return "null";
    case "json_object": return "map";
    case "json_array": return "list";
    case "json": return "any";
    default: return "string";
  }
}

function appendSchemaSuggestions(suggestions, selector, schema, depth = 0) {
  const type = schema?.type ?? "any";
  suggestions.push({ selector, type });
  if (depth >= 8 || !schema || typeof schema !== "object") return;
  if (type === "map") {
    for (const [name, child] of Object.entries(schema.properties ?? {})) {
      appendSchemaSuggestions(suggestions, [...selector, name], child, depth + 1);
    }
  }
  if (type === "list" && schema.items) appendSchemaSuggestions(suggestions, [...selector, "0"], schema.items, depth + 1);
}

// formatPlaceholder renders a selector as the {{#selector.path#}} token the
// backend's system-prompt interpolator (interpolateSystemPrompt in
// internal/workflow/service/executor.go) resolves at run time. This is the
// portai-compatible reference syntax.
export function formatPlaceholder(selector) {
  return `{{#${formatSelector(selector)}#}}`;
}

// insertPlaceholderAtCursor splices a variable placeholder into free text at
// the given selection range, replacing any selected text. Returns the new
// text plus the cursor position right after the inserted token, so callers
// can restore focus without recomputing offsets.
export function insertPlaceholderAtCursor(text, selectionStart, selectionEnd, selector) {
  const value = String(text ?? "");
  const start = clampOffset(selectionStart, value.length);
  const end = clampOffset(selectionEnd, value.length);
  const [from, to] = start <= end ? [start, end] : [end, start];
  const token = formatPlaceholder(selector);
  return {
    text: value.slice(0, from) + token + value.slice(to),
    cursor: from + token.length,
  };
}

function clampOffset(offset, length) {
  const numeric = Number.isInteger(offset) ? offset : length;
  return Math.min(Math.max(numeric, 0), length);
}

export function upstreamNodeIDs(edges = [], currentNodeId = "") {
  const predecessors = new Map();
  for (const edge of edges) {
    const source = edge.source ?? edge.from;
    const target = edge.target ?? edge.to;
    if (!source || !target) continue;
    if (!predecessors.has(target)) predecessors.set(target, []);
    predecessors.get(target).push(source);
  }
  const result = new Set();
  const queue = [...(predecessors.get(currentNodeId) ?? [])];
  while (queue.length) {
    const nodeID = queue.shift();
    if (!nodeID || result.has(nodeID)) continue;
    result.add(nodeID);
    queue.push(...(predecessors.get(nodeID) ?? []));
  }
  return result;
}
