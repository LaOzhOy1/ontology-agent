import assert from "node:assert/strict";
import test from "node:test";

import { applyNodeTextDelta, applyNodeTodoSnapshot, normalizeRunEvent, resetNodeTextStream } from "./run-events.js";

test("text delta events preserve their fragment and streaming state", () => {
  const event = normalizeRunEvent({
    type: "text_delta",
    run_id: "run-a",
    node_id: "agent",
    node_type: "agent",
    status: "streaming",
    delta: "你",
  });

  assert.equal(event.type, "text_delta");
  assert.equal(event.status, "running");
  assert.equal(event.delta, "你");
  assert.equal(event.source, "backend-sse");
});

test("text reset events remain transient streaming events", () => {
  const event = normalizeRunEvent({
    type: "text_reset",
    run_id: "run-a",
    node_id: "agent",
    status: "streaming",
  });

  assert.equal(event.type, "text_reset");
  assert.equal(event.status, "running");
  assert.equal(event.delta, "");
});

test("node streaming output accumulates text without dropping structured fields", () => {
  const first = applyNodeTextDelta(null, normalizeRunEvent({
    type: "text_delta",
    run_id: "run-a",
    node_id: "agent",
    node_type: "agent",
    delta: "你",
  }));
  const second = applyNodeTextDelta({
    ...first,
    output: { text: first.output.text, finish_reason: "stop" },
  }, normalizeRunEvent({
    type: "text_delta",
    run_id: "run-a",
    node_id: "agent",
    node_type: "agent",
    delta: "好",
  }));

  assert.equal(second.status, "running");
  assert.deepEqual(second.output, { text: "你好", finish_reason: "stop" });
  assert.deepEqual(second.events, []);
});

test("node streaming reset clears the live text output", () => {
  const record = resetNodeTextStream({
    runId: "run-a",
    nodeId: "agent",
    nodeType: "agent",
    status: "running",
    output: { text: "draft", think: "reasoning" },
    events: [],
  }, normalizeRunEvent({
    type: "text_reset",
    run_id: "run-a",
    node_id: "agent",
    node_type: "agent",
  }));

  assert.deepEqual(record.output, { text: "", think: "reasoning" });
});

test("todo update events stay transient and keep their todo snapshot", () => {
  const event = normalizeRunEvent({
    type: "todo_update",
    status: "streaming",
    run_id: "run-a",
    node_id: "agent_x",
    todos: [
      { title: "查询本体", status: "done" },
      { title: "生成 SPARQL", status: "in_progress" },
    ],
  });

  assert.equal(event.type, "todo_update");
  assert.equal(event.status, "running");
  assert.equal(event.todos.length, 2);
  assert.equal(event.todos[0].title, "查询本体");
});

test("non todo events carry no todo snapshot", () => {
  const event = normalizeRunEvent({ type: "node_started", run_id: "run-a", node_id: "agent_x" });
  assert.equal(event.todos, null);
});

test("todo snapshots replace the record's todo list", () => {
  const record = {
    runId: "run-a",
    nodeId: "agent_x",
    status: "running",
    output: { text: "draft" },
    events: [],
  };
  const next = applyNodeTodoSnapshot(record, [
    { title: "查询本体", status: "done" },
    { title: "整理结果", status: "pending" },
  ]);

  assert.deepEqual(next.todos, [
    { title: "查询本体", status: "done" },
    { title: "整理结果", status: "pending" },
  ]);
  assert.deepEqual(next.output, { text: "draft" });
  assert.equal(record.todos, undefined);

  const replaced = applyNodeTodoSnapshot(next, [{ title: "整理结果", status: "in_progress" }]);
  assert.deepEqual(replaced.todos, [{ title: "整理结果", status: "in_progress" }]);
});

test("todo snapshot reducer tolerates missing record and malformed items", () => {
  assert.equal(applyNodeTodoSnapshot(null, [{ title: "a", status: "done" }]), null);
  const record = { runId: "run-a", nodeId: "agent_x" };
  assert.equal(applyNodeTodoSnapshot(record, null), record);
  assert.deepEqual(applyNodeTodoSnapshot(record, [{ status: "DONE" }, null]).todos, [
    { title: "", status: "done" },
    { title: "", status: "" },
  ]);
});
