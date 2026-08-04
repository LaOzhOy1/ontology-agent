export const MIN_ZOOM = 0.25;
export const MAX_ZOOM = 2;
export const ZOOM_STEPS = Object.freeze([0.25, 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2]);

export function normalizeViewport(viewport = {}) {
  return {
    x: finiteNumber(viewport.x, 0),
    y: finiteNumber(viewport.y, 0),
    zoom: clamp(finiteNumber(viewport.zoom, 1), MIN_ZOOM, MAX_ZOOM),
  };
}

export function screenToFlow(clientPoint, canvasRect, viewport) {
  const normalized = normalizeViewport(viewport);
  return {
    x: (clientPoint.x - canvasRect.left - normalized.x) / normalized.zoom,
    y: (clientPoint.y - canvasRect.top - normalized.y) / normalized.zoom,
  };
}

export function flowToScreen(flowPoint, viewport) {
  const normalized = normalizeViewport(viewport);
  return {
    x: flowPoint.x * normalized.zoom + normalized.x,
    y: flowPoint.y * normalized.zoom + normalized.y,
  };
}

// anchor is relative to the top-left corner of the canvas.
export function zoomAtPoint(viewport, nextZoom, anchor) {
  const current = normalizeViewport(viewport);
  const zoom = clamp(finiteNumber(nextZoom, current.zoom), MIN_ZOOM, MAX_ZOOM);
  const flowX = (anchor.x - current.x) / current.zoom;
  const flowY = (anchor.y - current.y) / current.zoom;
  return {
    x: anchor.x - flowX * zoom,
    y: anchor.y - flowY * zoom,
    zoom,
  };
}

export function nextZoomStep(zoom, direction) {
  const current = clamp(finiteNumber(zoom, 1), MIN_ZOOM, MAX_ZOOM);
  if (direction > 0) return ZOOM_STEPS.find((step) => step > current + 0.001) ?? MAX_ZOOM;
  return [...ZOOM_STEPS].reverse().find((step) => step < current - 0.001) ?? MIN_ZOOM;
}

export function fitViewport(nodes, canvasSize, nodeSize, padding = 64) {
  if (!Array.isArray(nodes) || nodes.length === 0) return { x: 0, y: 0, zoom: 1 };

  const width = Math.max(1, finiteNumber(nodeSize?.width, 0));
  const height = Math.max(1, finiteNumber(nodeSize?.height, 0));
  const minX = Math.min(...nodes.map((node) => finiteNumber(node.x, 0)));
  const minY = Math.min(...nodes.map((node) => finiteNumber(node.y, 0)));
  const maxX = Math.max(...nodes.map((node) => finiteNumber(node.x, 0) + width));
  const maxY = Math.max(...nodes.map((node) => finiteNumber(node.y, 0) + height));
  const boundsWidth = Math.max(1, maxX - minX);
  const boundsHeight = Math.max(1, maxY - minY);
  const canvasWidth = Math.max(1, finiteNumber(canvasSize?.width, 1));
  const canvasHeight = Math.max(1, finiteNumber(canvasSize?.height, 1));
  const safePadding = Math.max(0, finiteNumber(padding, 0));
  const availableWidth = Math.max(1, canvasWidth - safePadding * 2);
  const availableHeight = Math.max(1, canvasHeight - safePadding * 2);
  const zoom = clamp(Math.min(availableWidth / boundsWidth, availableHeight / boundsHeight, 1.25), MIN_ZOOM, MAX_ZOOM);

  return {
    x: (canvasWidth - boundsWidth * zoom) / 2 - minX * zoom,
    y: (canvasHeight - boundsHeight * zoom) / 2 - minY * zoom,
    zoom,
  };
}

function finiteNumber(value, fallback) {
  return Number.isFinite(Number(value)) ? Number(value) : fallback;
}

function clamp(value, min, max) {
  return Math.min(Math.max(value, min), max);
}
