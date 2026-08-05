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

export function variableSuggestions(nodes, currentNodeId = "", edges = null) {
  const suggestions = [{ selector: ["sys", "input"], type: "any" }];
  const upstream = Array.isArray(edges) ? upstreamNodeIDs(edges, currentNodeId) : null;
  for (const node of nodes ?? []) {
    if (!node?.id || node.id === currentNodeId) continue;
    if (upstream && !upstream.has(node.id)) continue;
    if (node.type === "trigger") {
      suggestions.push({ selector: [node.id], type: "any" });
      continue;
    }
    if (node.type === "code") {
      const outputs = node.config?.outputs ?? {};
      for (const [name, schema] of Object.entries(outputs)) appendSchemaSuggestions(suggestions, [node.id, name], schema);
      continue;
    }
    if (node.type === "if_else") {
      suggestions.push({ selector: [node.id, "result"], type: "boolean" });
      suggestions.push({ selector: [node.id, "selected_case_id"], type: "string" });
      continue;
    }
    if (node.type === "for") {
      suggestions.push({ selector: [node.id, "items"], type: "list" });
      suggestions.push({ selector: [node.id, "errors"], type: "map" });
      continue;
    }
    suggestions.push({ selector: [node.id], type: node.type === "agent" ? "string" : "any" });
  }
  return suggestions;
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
