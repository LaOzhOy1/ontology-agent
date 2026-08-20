import test from "node:test";
import assert from "node:assert/strict";
import {
  REQUIREMENT_WATCHDOG_MS,
  createRequirementSession,
  normalizeRequirementSession,
  requirementSessionExpired,
  requirementSessionLocksEditor,
} from "./requirement-session.js";

test("requirement sessions carry a bounded watchdog deadline", () => {
  const session = createRequirementSession("demo-agent", "builder-session", 1000);
  assert.equal(session.status, "running");
  assert.equal(session.deadlineAt, 1000 + REQUIREMENT_WATCHDOG_MS);
  assert.equal(requirementSessionExpired(session, session.deadlineAt - 1), false);
  assert.equal(requirementSessionExpired(session, session.deadlineAt), true);
});

test("requirement session restore normalizes messages and rejects missing agents", () => {
  assert.equal(normalizeRequirementSession({ status: "running" }), null);
  const restored = normalizeRequirementSession({
    agentId: " demo ",
    status: "running",
    deadlineAt: 42,
    messages: [{ role: "user", content: "change it", status: "completed" }],
  });
  assert.equal(restored.agentId, "demo");
  assert.equal(restored.messages[0].channel, "requirement");
  assert.equal(restored.messages[0].content, "change it");
});

test("only running requirement sessions lock workflow editing", () => {
  assert.equal(requirementSessionLocksEditor({ status: "running" }), true);
  for (const status of ["completed", "failed", "stopped", "timed_out"]) {
    assert.equal(requirementSessionLocksEditor({ status }), false);
  }
  assert.equal(requirementSessionLocksEditor(null), false);
});
