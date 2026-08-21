export const CHAT_SESSION_STORAGE_KEY = "ontoagent.chat.session.v1";

export function createChatSession() {
  return {
    version: 1,
    agentUID: "",
    chatID: "",
    inputDraft: "",
  };
}

export function normalizeChatSession(value) {
  if (!value || typeof value !== "object") return createChatSession();
  return {
    version: 1,
    agentUID: stringValue(value.agentUID),
    chatID: stringValue(value.chatID),
    inputDraft: stringValue(value.inputDraft),
  };
}

export function messageFromChatRecord(record) {
  const metadata = objectValue(record?.metadata);
  const status = metadata.waiting_human
    ? "waiting"
    : messageStatus(record?.role, record?.status);
  return {
    id: stringValue(record?.message_id) || `chat-message-${Date.now().toString(36)}`,
    persistedID: stringValue(record?.message_id),
    runId: stringValue(record?.run_id),
    role: record?.role === "user" ? "user" : "assistant",
    channel: "published",
    content: stringValue(record?.content),
    think: stringValue(metadata.think),
    todos: Array.isArray(metadata.todos) ? metadata.todos : [],
    status,
    createdAt: Date.parse(record?.created_at) || Date.now(),
    nodeCount: numberValue(metadata.node_count),
    waitingOutput: objectValue(metadata.waiting_human),
    errorCode: stringValue(record?.error_code),
  };
}

export function pendingResumeFromChatMessages(messages) {
  const waiting = [...messages].reverse().find((message) => (
    message.role === "assistant"
    && message.status === "waiting"
    && message.runId
  ));
  if (!waiting) return null;
  return {
    runId: waiting.runId,
    replyID: waiting.id,
    prompt: stringValue(waiting.waitingOutput?.human_prompt),
    options: Array.isArray(waiting.waitingOutput?.options) ? waiting.waitingOutput.options : [],
  };
}

export function applyChatStreamEnvelope(message, envelope, workflowEvent = null) {
  if (envelope?.run_id) message.runId = envelope.run_id;
  if (envelope?.message_id) message.persistedID = envelope.message_id;
  let pendingResume = null;
  if (workflowEvent) {
    if (workflowEvent.type === "text_delta" && workflowEvent.delta) {
      message.content += workflowEvent.delta;
    } else if (workflowEvent.type === "text_reset") {
      message.content = "";
    } else if (workflowEvent.type === "think_delta" && workflowEvent.delta) {
      message.think += workflowEvent.delta;
    } else if (workflowEvent.type === "todo_update") {
      message.todos = Array.isArray(workflowEvent.todos) ? workflowEvent.todos : [];
    }
    if (workflowEvent.status === "waiting_human") {
      const output = objectValue(workflowEvent.output_json ?? workflowEvent.output);
      message.status = "waiting";
      message.waitingOutput = output;
      pendingResume = {
        runId: message.runId || workflowEvent.run_id,
        replyID: message.id,
        prompt: stringValue(output.human_prompt),
        options: Array.isArray(output.options) ? output.options : [],
      };
    }
  }
  switch (envelope?.type) {
    case "run_completed":
      message.status = "completed";
      if (envelope.content) message.content = envelope.content;
      break;
    case "run_waiting_human":
      message.status = "waiting";
      if (envelope.content) message.content = envelope.content;
      pendingResume ??= {
        runId: message.runId,
        replyID: message.id,
        prompt: stringValue(message.waitingOutput?.human_prompt),
        options: Array.isArray(message.waitingOutput?.options) ? message.waitingOutput.options : [],
      };
      break;
    case "run_failed":
      message.status = "failed";
      message.content = stringValue(envelope.error_message) || message.content;
      message.errorCode = stringValue(envelope.error_code);
      break;
    case "run_interrupted":
      message.status = "stopped";
      message.content = stringValue(envelope.error_message) || message.content;
      message.errorCode = stringValue(envelope.error_code);
      break;
  }
  return pendingResume;
}

export function newChatRequestID() {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID();
  return `chat-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

function messageStatus(role, status) {
  if (role === "user") return "completed";
  switch (status) {
    case "pending":
    case "streaming":
      return "running";
    case "failed":
      return "failed";
    case "interrupted":
      return "stopped";
    default:
      return "completed";
  }
}

function objectValue(value) {
  if (value && typeof value === "object" && !Array.isArray(value)) return value;
  if (typeof value === "string" && value.trim()) {
    try {
      const parsed = JSON.parse(value);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) return parsed;
    } catch {
      return {};
    }
  }
  return {};
}

function stringValue(value) {
  return typeof value === "string" ? value : "";
}

function numberValue(value) {
  return Number.isFinite(Number(value)) ? Number(value) : 0;
}
