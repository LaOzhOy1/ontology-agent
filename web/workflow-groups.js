export const GROUP_MIN_WIDTH = 240;
export const GROUP_MIN_HEIGHT = 160;
export const GROUP_DEFAULT_WIDTH = 480;
export const GROUP_DEFAULT_HEIGHT = 320;

export function normalizeGroups(groups) {
  if (!Array.isArray(groups)) return [];
  return groups.map(normalizeGroup).filter(Boolean);
}

export function normalizeGroup(group) {
  if (!group || typeof group !== "object") return null;
  const id = String(group.id ?? "").trim();
  if (!id) return null;
  const size = clampGroupSize(Number(group.width), Number(group.height));
  return {
    id,
    name: String(group.name ?? "").trim(),
    x: Number.isFinite(Number(group.x)) ? Number(group.x) : 0,
    y: Number.isFinite(Number(group.y)) ? Number(group.y) : 0,
    width: size.width,
    height: size.height,
  };
}

export function toDslGroup(group) {
  const size = clampGroupSize(Number(group.width), Number(group.height));
  return {
    id: String(group.id),
    name: String(group.name ?? "").trim(),
    x: Math.round(Number(group.x) || 0),
    y: Math.round(Number(group.y) || 0),
    width: Math.round(size.width),
    height: Math.round(size.height),
  };
}

export function clampGroupSize(width, height) {
  return {
    width: Math.max(GROUP_MIN_WIDTH, Number.isFinite(width) ? width : GROUP_DEFAULT_WIDTH),
    height: Math.max(GROUP_MIN_HEIGHT, Number.isFinite(height) ? height : GROUP_DEFAULT_HEIGHT),
  };
}

export function groupContainsNode(group, node, nodeSize) {
  const centerX = node.x + nodeSize.width / 2;
  const centerY = node.y + nodeSize.height / 2;
  return (
    centerX >= group.x
    && centerX <= group.x + group.width
    && centerY >= group.y
    && centerY <= group.y + group.height
  );
}
