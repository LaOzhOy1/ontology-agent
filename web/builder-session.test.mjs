import assert from "node:assert/strict";
import test from "node:test";

import { createBuilderSession, normalizeBuilderSession } from "./builder-session.js";

test("builder session cache stores only selection and unsent draft", () => {
  const session = createBuilderSession(1000);
  assert.equal(session.threadID, "");
  assert.equal(session.targetID, "new-agent");
  assert.equal(session.inputDraft, "");
  assert.equal(session.createdAt, 1000);
});

test("builder session restore drops legacy authoritative conversation data", () => {
  const session = normalizeBuilderSession({
    threadID: " thread-a ",
    targetID: " demo ",
    inputDraft: " unfinished ",
    messages: [{ role: "assistant", text: "plan", status: "waiting" }],
    pendingResume: { runID: "run-a", replyID: "message-a", prompt: "approve?" },
  });
  assert.equal(session.threadID, "thread-a");
  assert.equal(session.targetID, "demo");
  assert.equal(session.inputDraft, " unfinished ");
  assert.equal("messages" in session, false);
  assert.equal("pendingResume" in session, false);
  assert.equal(normalizeBuilderSession(null), null);
});
