import assert from "node:assert/strict";
import test from "node:test";

import { normalizeRunEvent } from "./run-events.js";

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
