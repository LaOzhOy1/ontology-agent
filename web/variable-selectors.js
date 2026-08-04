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

export function variableSuggestions(nodes, currentNodeId = "") {
  const suggestions = [{ selector: ["sys", "input"], type: "any" }];
  for (const node of nodes ?? []) {
    if (!node?.id || node.id === currentNodeId) continue;
    if (node.type === "trigger") {
      suggestions.push({ selector: [node.id], type: "any" });
      continue;
    }
    if (node.type === "code") {
      const outputs = node.config?.outputs ?? {};
      for (const [name, schema] of Object.entries(outputs)) {
        suggestions.push({ selector: [node.id, name], type: schema?.type ?? "any" });
      }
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
