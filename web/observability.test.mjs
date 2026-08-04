import assert from "node:assert/strict";
import test from "node:test";

import { buildTraceSteps, formatDuration, runQueryParams, timeRangeStart } from "./observability.js";

test("run query omits all filters and converts time ranges", () => {
  const now = new Date("2026-08-05T08:00:00.000Z");
  const params = runQueryParams({ agent_id: " agent-a ", status: "failed", time_range: "7d", page: 2, page_size: 50 }, now);
  assert.equal(params.get("agent_id"), "agent-a");
  assert.equal(params.get("status"), "failed");
  assert.equal(params.get("start"), "2026-07-29T08:00:00.000Z");
  assert.equal(params.get("page"), "2");
  assert.equal(params.get("page_size"), "50");
  assert.equal(timeRangeStart("all", now), null);
});

test("trace events are paired into ordered node steps", () => {
  const steps = buildTraceSteps([
    { node_id: "agent", node_type: "agent", status: "completed", timestamp: "2026-08-05T08:00:01.250Z", duration_ms: 250, output: { text: "ok" }, process: [{ kind: "llm" }] },
    { node_id: "agent", node_type: "agent", status: "started", timestamp: "2026-08-05T08:00:01.000Z", input: "hello" },
    { node_id: "end", node_type: "end", status: "failed", timestamp: "2026-08-05T08:00:02.000Z", duration_ms: 10, error: "boom" },
  ]);
  assert.equal(steps.length, 2);
  assert.deepEqual(steps[0], {
    id: "agent-1",
    node_id: "agent",
    node_type: "agent",
    status: "completed",
    started_at: "2026-08-05T08:00:01.000Z",
    finished_at: "2026-08-05T08:00:01.250Z",
    duration_ms: 250,
    input: "hello",
    output: { text: "ok" },
    process: [{ kind: "llm" }],
    error: "",
  });
  assert.equal(steps[1].status, "failed");
  assert.equal(steps[1].error, "boom");
});

test("duration formatting stays compact", () => {
  assert.equal(formatDuration(42), "42 ms");
  assert.equal(formatDuration(1250), "1.25 s");
  assert.equal(formatDuration(65_000), "1m 5s");
});
