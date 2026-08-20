import assert from "node:assert/strict";
import test from "node:test";

import {
  countCompletedWorkflowNodes,
  findChatDisplaySource,
  findStreamingReplyNode,
  findWorkflowEndOutput,
  workflowReplyText,
} from "./workflow-debug-chat.js";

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

test("workflow chat renders common wrapped output fields as assistant text", () => {
  assert.equal(workflowReplyText({ output: "**注册资本**：4114113.182" }), "**注册资本**：4114113.182");
  assert.equal(workflowReplyText({ answer: "done" }), "done");
  assert.match(workflowReplyText({ value: 1 }), /"value": 1/);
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

test("workflow chat streams only for a linear Trigger Agent End graph", () => {
  const nodes = [
    { id: "start", type: "trigger" },
    { id: "agent", type: "agent" },
    { id: "end", type: "end" },
  ];
  assert.equal(findStreamingReplyNode(nodes, [
    { source: "start", target: "agent" },
    { source: "agent", target: "end" },
  ]), "agent");

  assert.equal(findStreamingReplyNode(
    [...nodes, { id: "code", type: "code" }],
    [
      { source: "start", target: "code" },
      { source: "code", target: "agent" },
      { source: "agent", target: "end" },
    ],
  ), null);
  assert.equal(findStreamingReplyNode(
    [...nodes, { id: "agent-2", type: "agent" }],
    [{ source: "agent", target: "end" }, { source: "agent-2", target: "end" }],
  ), null);
  assert.equal(findStreamingReplyNode(
    [...nodes, { id: "loop", type: "for" }],
    [
      { source: "start", target: "loop" },
      { source: "loop", target: "agent" },
      { source: "agent", target: "end" },
    ],
  ), null);
});

test("chat display source follows the End output selector to its agent node", () => {
  const nodes = [
    { id: "start", type: "trigger", config: {} },
    { id: "agent_x", type: "agent", config: { chat_display: { think: true, todolist: true } } },
    { id: "agent_y", type: "agent", config: { chat_display: { think: false, todolist: false } } },
    { id: "end", type: "end", config: { outputs: [{ name: "answer", selector: ["agent_x", "text"] }] } },
  ];

  assert.deepEqual(findChatDisplaySource(nodes), { nodeId: "agent_x", think: true, todolist: true });
});

test("chat display source is null without an End node or agent selector", () => {
  assert.equal(findChatDisplaySource([{ id: "agent_x", type: "agent", config: {} }]), null);
  assert.equal(findChatDisplaySource([
    { id: "agent_x", type: "agent", config: {} },
    { id: "end", type: "end", config: { outputs: [{ name: "ok", selector: ["start", "text"] }] } },
  ]), null);
  assert.equal(findChatDisplaySource([
    { id: "end", type: "end", config: { outputs: [] } },
  ]), null);
});

test("chat display source defaults missing chat_display to unchecked", () => {
  const nodes = [
    { id: "agent_x", type: "agent", config: {} },
    { id: "end", type: "end", config: { outputs: [{ name: "answer", selector: ["agent_x", "text"] }] } },
  ];

  assert.deepEqual(findChatDisplaySource(nodes), { nodeId: "agent_x", think: false, todolist: false });
});
