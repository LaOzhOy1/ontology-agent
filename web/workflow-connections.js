export function sourceHandles(node) {
  if (!node || node.type === "end") return [];
  if (node.type !== "if_else") return [{ id: "", label: "" }];

  const handles = (node.config?.cases ?? []).map((conditionCase, index) => ({
    id: String(conditionCase.id ?? `case_${index + 1}`),
    label: String(conditionCase.id ?? `case_${index + 1}`),
  }));
  const elseID = String(node.config?.else_case_id ?? "else");
  handles.push({ id: elseID, label: elseID });
  return handles.filter((handle, index, items) => items.findIndex((candidate) => candidate.id === handle.id) === index);
}

export function portPoint(node, kind, handleID, nodeSize) {
  const width = nodeSize.width;
  const height = nodeSize.height;
  if (kind === "target") return { x: node.x, y: node.y + height / 2 };

  const handles = sourceHandles(node);
  const index = Math.max(0, handles.findIndex((handle) => handle.id === String(handleID ?? "")));
  return {
    x: node.x + width,
    y: node.y + (height * (index + 1)) / (handles.length + 1),
  };
}

export function bezierPath(sourcePoint, targetPoint) {
  const distance = targetPoint.x - sourcePoint.x;
  const controlOffset = Math.max(48, Math.abs(distance) / 2);
  return `M ${sourcePoint.x} ${sourcePoint.y} C ${sourcePoint.x + controlOffset} ${sourcePoint.y}, ${targetPoint.x - controlOffset} ${targetPoint.y}, ${targetPoint.x} ${targetPoint.y}`;
}

export function validateConnection(nodes, edges, connection) {
  const source = nodes.find((node) => node.id === connection.source);
  const target = nodes.find((node) => node.id === connection.target);
  if (!source || !target) return { valid: false, reason: "missing_node" };
  if (source.type === "end" || target.type === "trigger") return { valid: false, reason: "invalid_direction" };
  if (source.id === target.id) return { valid: false, reason: "self" };

  const sourceHandle = String(connection.sourceHandle ?? "");
  if (!sourceHandles(source).some((handle) => handle.id === sourceHandle)) {
    return { valid: false, reason: "invalid_handle" };
  }
  const duplicate = edges.some(
    (edge) => edge.source === source.id && edge.target === target.id && String(edge.sourceHandle ?? "") === sourceHandle,
  );
  if (duplicate) return { valid: false, reason: "duplicate" };
  if (createsCycle(edges, source.id, target.id)) return { valid: false, reason: "cycle" };
  return { valid: true, reason: "" };
}

function createsCycle(edges, sourceID, targetID) {
  const successors = new Map();
  for (const edge of edges) {
    if (!successors.has(edge.source)) successors.set(edge.source, []);
    successors.get(edge.source).push(edge.target);
  }
  const pending = [targetID];
  const visited = new Set();
  while (pending.length) {
    const current = pending.pop();
    if (current === sourceID) return true;
    if (visited.has(current)) continue;
    visited.add(current);
    pending.push(...(successors.get(current) ?? []));
  }
  return false;
}
