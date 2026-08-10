import assert from "node:assert/strict";
import test from "node:test";

import { applyNodeTextDelta, normalizeRunEvent, resetNodeTextStream } from "./run-events.js";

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
