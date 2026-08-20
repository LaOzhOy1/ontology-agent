import assert from "node:assert/strict";
import test from "node:test";

import {
  countCompletedWorkflowNodes,
  findChatDisplaySource,
  findStreamingReplyNode,
  findWorkflowEndOutput,
  isPinnedToBottom,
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

test("workflow chat streams from the agent feeding End in a linear graph", () => {
  const nodes = [
    { id: "start", type: "trigger" },
    { id: "agent", type: "agent" },
    { id: "end", type: "end" },
  ];
  assert.equal(findStreamingReplyNode(nodes, [
    { source: "start", target: "agent" },
    { source: "agent", target: "end" },
  ]), "agent");
});

test("workflow chat streams through an aggregator between agent and End", () => {
  const nodes = [
    { id: "start", type: "trigger" },
    { id: "safety", type: "tool" },
    { id: "summarize", type: "agent" },
    { id: "result_merge", type: "variable_aggregator" },
    { id: "end", type: "end" },
  ];
  assert.equal(findStreamingReplyNode(nodes, [
    { source: "start", target: "safety" },
    { source: "safety", target: "summarize" },
    { source: "summarize", target: "result_merge" },
    { source: "result_merge", target: "end" },
  ]), "summarize");

  // A direct agent -> End edge wins even in a richer topology.
  assert.equal(findStreamingReplyNode(nodes, [
    { source: "start", target: "safety" },
    { source: "safety", target: "summarize" },
    { source: "summarize", target: "end" },
  ]), "summarize");
});

test("workflow chat does not stream when no agent feeds End", () => {
  const nodes = [
    { id: "start", type: "trigger" },
    { id: "code", type: "code" },
    { id: "agent", type: "agent" },
    { id: "end", type: "end" },
  ];
  // End is fed by a code node; the parallel agent branch never reaches it.
  assert.equal(findStreamingReplyNode(nodes, [
    { source: "start", target: "agent" },
    { source: "start", target: "code" },
    { source: "code", target: "end" },
  ]), null);
  // Aggregator fed only by non-agent nodes.
  assert.equal(findStreamingReplyNode([
    ...nodes,
    { id: "merge", type: "variable_aggregator" },
  ], [
    { source: "start", target: "code" },
    { source: "code", target: "merge" },
    { source: "agent", target: "code" },
    { source: "merge", target: "end" },
  ]), null);
  // No End node at all.
  assert.equal(findStreamingReplyNode([
    { id: "start", type: "trigger" },
    { id: "agent", type: "agent" },
  ], [{ source: "start", target: "agent" }]), null);
});

test("chat display flags come from the End node, content source from its outputs", () => {
  const nodes = [
    { id: "start", type: "trigger", config: {} },
    { id: "agent_x", type: "agent", config: {} },
    { id: "agent_y", type: "agent", config: {} },
    {
      id: "end",
      type: "end",
      config: {
        outputs: [{ name: "answer", selector: ["agent_x", "text"] }],
        chat_display: { think: true, todolist: true },
      },
    },
  ];

  assert.deepEqual(findChatDisplaySource(nodes), { nodeId: "agent_x", think: true, todolist: true });
});

test("chat display source is null when the End node opts into nothing", () => {
  const agent = { id: "agent_x", type: "agent", config: {} };
  // No chat_display at all.
  assert.equal(findChatDisplaySource([
    agent,
    { id: "end", type: "end", config: { outputs: [{ name: "a", selector: ["agent_x", "text"] }] } },
  ]), null);
  // Both flags unchecked.
  assert.equal(findChatDisplaySource([
    agent,
    {
      id: "end",
      type: "end",
      config: {
        outputs: [{ name: "a", selector: ["agent_x", "text"] }],
        chat_display: { think: false, todolist: false },
      },
    },
  ]), null);
  // No End node at all.
  assert.equal(findChatDisplaySource([agent]), null);
});

test("chat display source is null when no agent feeds the End outputs", () => {
  const chatDisplay = { think: true, todolist: false };
  assert.equal(findChatDisplaySource([
    { id: "agent_x", type: "agent", config: {} },
    {
      id: "end",
      type: "end",
      config: { outputs: [{ name: "ok", selector: ["start", "text"] }], chat_display: chatDisplay },
    },
  ]), null);
  assert.equal(findChatDisplaySource([
    { id: "end", type: "end", config: { outputs: [], chat_display: chatDisplay } },
  ]), null);
});

test("isPinnedToBottom follows the stream only at the scroll bottom", () => {
  // Exactly at the bottom.
  assert.equal(isPinnedToBottom(140, 100, 240), true);
  // Within the threshold counts as pinned.
  assert.equal(isPinnedToBottom(120, 100, 240), true);
  // Scrolled up beyond the threshold stops following.
  assert.equal(isPinnedToBottom(50, 100, 240), false);
  // Content shorter than the container is always pinned.
  assert.equal(isPinnedToBottom(0, 100, 80), true);
  // A collapsed/hidden box (zero metrics) is treated as pinned, no-op scroll.
  assert.equal(isPinnedToBottom(0, 0, 0), true);
});
