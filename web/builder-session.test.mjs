import assert from "node:assert/strict";
import test from "node:test";

import { createBuilderSession, normalizeBuilderSession } from "./builder-session.js";

test("builder sessions keep a stable session id and target", () => {
  const session = createBuilderSession(1000);
  assert.equal(session.sessionID, "builder-rs");
  assert.equal(session.targetID, "new-agent");
});

test("builder session restore normalizes messages and pending approval", () => {
  const session = normalizeBuilderSession({
    sessionID: " builder-a ",
    targetID: " demo ",
    messages: [{ role: "assistant", text: "plan", status: "waiting" }],
    pendingResume: { runID: "run-a", replyID: "message-a", prompt: "approve?" },
  });
  assert.equal(session.sessionID, "builder-a");
  assert.equal(session.targetID, "demo");
  assert.equal(session.messages[0].status, "waiting");
  assert.equal(session.pendingResume.runID, "run-a");
  assert.equal(normalizeBuilderSession({}), null);
});
