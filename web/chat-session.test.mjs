import test from "node:test";
import assert from "node:assert/strict";

import {
  applyChatStreamEnvelope,
  createChatSession,
  messageFromChatRecord,
  normalizeChatSession,
  pendingResumeFromChatMessages,
} from "./chat-session.js";

test("Chat session cache contains only selection and unsent draft", () => {
  assert.deepEqual(normalizeChatSession({
    version: 9,
    agentUID: "agent-a",
    chatID: "chat-a",
    inputDraft: "unsent",
    messages: [{ content: "must be dropped" }],
    pendingResume: { runId: "must-be-dropped" },
  }), {
    version: 1,
    agentUID: "agent-a",
    chatID: "chat-a",
    inputDraft: "unsent",
  });
  assert.deepEqual(normalizeChatSession(null), createChatSession());
});

test("persisted waiting message restores the Chat-specific Resume target", () => {
  const message = messageFromChatRecord({
    message_id: "message-a",
    run_id: "run-a",
    role: "assistant",
    status: "streaming",
    content: "Please approve",
    metadata: {
      waiting_human: {
        human_prompt: "Approve?",
        options: [{ id: "yes", label: "Yes" }],
      },
    },
    created_at: "2026-08-21T08:00:00Z",
  });
  message.status = "waiting";
  assert.deepEqual(pendingResumeFromChatMessages([message]), {
    runId: "run-a",
    replyID: "message-a",
    prompt: "Approve?",
    options: [{ id: "yes", label: "Yes" }],
  });
});

test("Chat stream folds deltas and terminal state into the durable placeholder", () => {
  const message = {
    id: "message-local",
    persistedID: "",
    runId: "",
    content: "",
    think: "",
    todos: [],
    status: "running",
  };
  applyChatStreamEnvelope(message, {
    type: "workflow_event",
    run_id: "run-a",
    message_id: "message-a",
  }, {
    type: "text_delta",
    delta: "partial",
  });
  applyChatStreamEnvelope(message, { type: "workflow_event" }, {
    type: "think_delta",
    delta: "reason",
  });
  applyChatStreamEnvelope(message, {
    type: "run_completed",
    content: "final",
  });
  assert.deepEqual(message, {
    id: "message-local",
    persistedID: "message-a",
    runId: "run-a",
    content: "final",
    think: "reason",
    todos: [],
    status: "completed",
  });
});
