import assert from "node:assert/strict";
import test from "node:test";

import {
  MAX_ZOOM,
  MIN_ZOOM,
  fitViewport,
  flowToScreen,
  nextZoomStep,
  normalizeViewport,
  screenToFlow,
  zoomAtPoint,
} from "./canvas-viewport.js";

test("screen and flow coordinates round-trip through a transformed viewport", () => {
  const viewport = { x: -140, y: 75, zoom: 1.5 };
  const canvasRect = { left: 20, top: 30 };
  const flowPoint = screenToFlow({ x: 330, y: 255 }, canvasRect, viewport);

  assert.deepEqual(flowPoint, { x: 300, y: 100 });
  const screenPoint = flowToScreen(flowPoint, viewport);
  assert.deepEqual(screenPoint, { x: 310, y: 225 });
});

test("zoomAtPoint keeps the flow coordinate beneath the cursor stable", () => {
  const anchor = { x: 400, y: 260 };
  const before = { x: 80, y: -40, zoom: 0.8 };
  const flowBefore = screenToFlow(anchor, { left: 0, top: 0 }, before);
  const after = zoomAtPoint(before, 1.5, anchor);
  const flowAfter = screenToFlow(anchor, { left: 0, top: 0 }, after);

  assert.deepEqual(flowAfter, flowBefore);
});

test("viewport zoom and stepped controls stay within the PortAI range", () => {
  assert.equal(normalizeViewport({ zoom: 0.01 }).zoom, MIN_ZOOM);
  assert.equal(normalizeViewport({ zoom: 9 }).zoom, MAX_ZOOM);
  assert.equal(nextZoomStep(1, 1), 1.25);
  assert.equal(nextZoomStep(1, -1), 0.75);
});

test("fitViewport centers all nodes inside the available canvas", () => {
  const viewport = fitViewport(
    [
      { x: -200, y: 50 },
      { x: 600, y: 350 },
    ],
    { width: 1000, height: 600 },
    { width: 208, height: 92 },
    50,
  );
  const topLeft = flowToScreen({ x: -200, y: 50 }, viewport);
  const bottomRight = flowToScreen({ x: 808, y: 442 }, viewport);

  assert.ok(topLeft.x >= 49 && topLeft.y >= 49);
  assert.ok(bottomRight.x <= 951 && bottomRight.y <= 551);
});

test("fitViewport resets an empty canvas", () => {
  assert.deepEqual(fitViewport([], { width: 900, height: 500 }, { width: 208, height: 92 }), {
    x: 0,
    y: 0,
    zoom: 1,
  });
});
