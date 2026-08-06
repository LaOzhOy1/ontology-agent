import assert from "node:assert/strict";
import test from "node:test";

import { removeNodeFromWorkflow } from "./workflow-node-actions.js";

test("removing a node also removes every connected edge and selects a neighbor", () => {
  const result = removeNodeFromWorkflow(
    [{ id: "start" }, { id: "agent" }, { id: "end" }],
    [{ id: "a", source: "start", target: "agent" }, { id: "b", source: "agent", target: "end" }],
    "agent",
  );
  assert.deepEqual(result.nodes.map((node) => node.id), ["start", "end"]);
  assert.deepEqual(result.edges, []);
  assert.equal(result.removedEdgeCount, 2);
  assert.equal(result.nextSelectedNodeId, "end");
});
