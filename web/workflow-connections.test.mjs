import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

import { bezierPath, hitTestEdge, portPoint, sourceHandles, validateConnection } from "./workflow-connections.js";

const nodes = [
  { id: "start", type: "trigger", x: 0, y: 0, config: {} },
  {
    id: "route",
    type: "if_else",
    x: 250,
    y: 0,
    config: { cases: [{ id: "yes" }], else_case_id: "no" },
  },
  { id: "end", type: "end", x: 500, y: 0, config: {} },
];

test("If/Else exposes one source port per case and the Else branch", () => {
  assert.deepEqual(sourceHandles(nodes[1]), [
    { id: "yes", label: "yes" },
    { id: "no", label: "no" },
  ]);
  assert.deepEqual(portPoint(nodes[1], "source", "yes", { width: 208, height: 92 }), {
    x: 458,
    y: 92 / 3,
  });
  assert.deepEqual(portPoint(nodes[1], "source", "no", { width: 208, height: 92 }), {
    x: 458,
    y: (92 * 2) / 3,
  });
});

test("connections reject duplicates, self-links, reverse trigger links, and cycles", () => {
  const edges = [
    { source: "start", target: "route" },
    { source: "route", target: "end", sourceHandle: "yes" },
  ];
  assert.deepEqual(validateConnection(nodes, edges, { source: "route", target: "end", sourceHandle: "yes" }), {
    valid: false,
    reason: "duplicate",
  });
  assert.equal(validateConnection(nodes, edges, { source: "route", target: "route", sourceHandle: "yes" }).reason, "self");
  assert.equal(validateConnection(nodes, edges, { source: "end", target: "start" }).reason, "invalid_direction");
  assert.equal(validateConnection(nodes, edges, { source: "route", target: "start", sourceHandle: "no" }).reason, "invalid_direction");
});

test("connection validation detects a graph cycle", () => {
  const graphNodes = [
    { id: "a", type: "code", config: {} },
    { id: "b", type: "agent", config: {} },
    { id: "c", type: "code", config: {} },
  ];
  const edges = [
    { source: "a", target: "b" },
    { source: "b", target: "c" },
  ];
  assert.equal(validateConnection(graphNodes, edges, { source: "c", target: "a" }).reason, "cycle");
  assert.equal(validateConnection(graphNodes, edges, { source: "a", target: "c" }).valid, true);
});

test("bezierPath bends correctly even when the target is behind the source", () => {
  assert.equal(bezierPath({ x: 300, y: 20 }, { x: 100, y: 80 }), "M 300 20 C 400 20, 0 80, 100 80");
});

test("edge geometry provides a canvas-level hit-test fallback", () => {
  const graphNodes = [
    { id: "a", type: "agent", x: 0, y: 0, config: {} },
    { id: "b", type: "end", x: 300, y: 0, config: {} },
  ];
  const edges = [{ id: "a-b", source: "a", target: "b" }];
  const nodeSize = { width: 208, height: 92 };
  assert.equal(hitTestEdge(graphNodes, edges, { x: 254, y: 55 }, nodeSize, 11), "a-b");
  assert.equal(hitTestEdge(graphNodes, edges, { x: 254, y: 70 }, nodeSize, 11), null);
});

test("the transparent node layer does not block edge hit targets", () => {
  const styles = readFileSync(new URL("./styles.css", import.meta.url), "utf8");
  assert.match(styles, /\.node-layer\s*\{[^}]*pointer-events:\s*none/s);
  assert.match(styles, /\.workflow-node\s*\{[^}]*pointer-events:\s*auto/s);
  assert.match(styles, /\.edge-hit-area\s*\{[^}]*pointer-events:\s*stroke/s);
});
