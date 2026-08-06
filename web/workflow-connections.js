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
  const { sourceControl, targetControl } = bezierGeometry(sourcePoint, targetPoint);
  return `M ${sourcePoint.x} ${sourcePoint.y} C ${sourceControl.x} ${sourceControl.y}, ${targetControl.x} ${targetControl.y}, ${targetPoint.x} ${targetPoint.y}`;
}

export function hitTestEdge(nodes, edges, point, nodeSize, tolerance = 11) {
  let closestEdgeID = null;
  let closestDistance = Number.POSITIVE_INFINITY;
  const safeTolerance = Math.max(0, Number(tolerance) || 0);

  for (const edge of edges) {
    const source = nodes.find((node) => node.id === edge.source);
    const target = nodes.find((node) => node.id === edge.target);
    if (!source || !target) continue;
    const sourcePoint = portPoint(source, "source", edge.sourceHandle, nodeSize);
    const targetPoint = portPoint(target, "target", "", nodeSize);
    const distance = distanceToBezier(point, sourcePoint, targetPoint, safeTolerance);
    if (distance <= safeTolerance && distance < closestDistance) {
      closestDistance = distance;
      closestEdgeID = edge.id;
    }
  }
  return closestEdgeID;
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
  if (createsCycle(edges, source.id, target.id) && !isLoopBackConnection(source, sourceHandle)) {
    return { valid: false, reason: "cycle" };
  }
  return { valid: true, reason: "" };
}

function isLoopBackConnection(source, sourceHandle) {
  return source.type === "if_else" && Boolean(source.config?.loop?.enabled)
    && String(source.config.loop.continue_case_id ?? "") === sourceHandle;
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

function bezierGeometry(sourcePoint, targetPoint) {
  const distance = targetPoint.x - sourcePoint.x;
  const controlOffset = Math.max(48, Math.abs(distance) / 2);
  return {
    sourceControl: { x: sourcePoint.x + controlOffset, y: sourcePoint.y },
    targetControl: { x: targetPoint.x - controlOffset, y: targetPoint.y },
  };
}

function distanceToBezier(point, sourcePoint, targetPoint, tolerance) {
  const { sourceControl, targetControl } = bezierGeometry(sourcePoint, targetPoint);
  const controlLength =
    pointDistance(sourcePoint, sourceControl)
    + pointDistance(sourceControl, targetControl)
    + pointDistance(targetControl, targetPoint);
  const sampleLength = Math.max(4, tolerance / 2);
  const samples = Math.min(128, Math.max(24, Math.ceil(controlLength / sampleLength)));
  let minimum = Number.POSITIVE_INFINITY;
  let previous = sourcePoint;
  for (let index = 1; index <= samples; index += 1) {
    const current = cubicBezierPoint(sourcePoint, sourceControl, targetControl, targetPoint, index / samples);
    minimum = Math.min(minimum, pointToSegmentDistance(point, previous, current));
    previous = current;
  }
  return minimum;
}

function cubicBezierPoint(start, controlA, controlB, end, progress) {
  const remaining = 1 - progress;
  return {
    x:
      remaining ** 3 * start.x
      + 3 * remaining ** 2 * progress * controlA.x
      + 3 * remaining * progress ** 2 * controlB.x
      + progress ** 3 * end.x,
    y:
      remaining ** 3 * start.y
      + 3 * remaining ** 2 * progress * controlA.y
      + 3 * remaining * progress ** 2 * controlB.y
      + progress ** 3 * end.y,
  };
}

function pointDistance(start, end) {
  return Math.hypot(end.x - start.x, end.y - start.y);
}

function pointToSegmentDistance(point, start, end) {
  const dx = end.x - start.x;
  const dy = end.y - start.y;
  if (dx === 0 && dy === 0) return pointDistance(point, start);
  const projection = ((point.x - start.x) * dx + (point.y - start.y) * dy) / (dx ** 2 + dy ** 2);
  const progress = Math.max(0, Math.min(1, projection));
  return Math.hypot(point.x - (start.x + progress * dx), point.y - (start.y + progress * dy));
}
