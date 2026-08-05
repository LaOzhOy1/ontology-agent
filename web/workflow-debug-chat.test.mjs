import assert from "node:assert/strict";
import test from "node:test";

import { countCompletedWorkflowNodes, findWorkflowEndOutput } from "./workflow-debug-chat.js";

test("workflow chat replies with the End output instead of a later parallel event", () => {
  const timeline = [
    { node_id: "trigger", node_type: "trigger", status: "success", output_json: "hello" },
    { node_id: "end", node_type: "end", status: "success", output_json: { answer: "done" } },
    { node_id: "slow_branch", node_type: "code", status: "success", output_json: "late branch" },
  ];

  assert.deepEqual(findWorkflowEndOutput(timeline, []), { found: true, value: { answer: "done" } });
});

test("workflow chat recognizes an End node when a legacy event omits node_type", () => {
  const timeline = [{ node_id: "finish", status: "success", output_json: ["a", "b"] }];
  const nodes = [{ id: "finish", type: "end" }];

  assert.deepEqual(findWorkflowEndOutput(timeline, nodes), { found: true, value: ["a", "b"] });
});

test("workflow chat reports missing End output and counts settled nodes once", () => {
  const timeline = [
    { node_id: "agent", status: "running" },
    { node_id: "agent", status: "success" },
    { node_id: "agent", status: "failed" },
    { node_id: "workflow", status: "failed" },
  ];

  assert.deepEqual(findWorkflowEndOutput(timeline, []), { found: false, value: null });
  assert.equal(countCompletedWorkflowNodes(timeline), 1);
});
