export const BUILDER_SESSION_STORAGE_KEY = "ontoagent.builder.session";

export function createBuilderSession(now = Date.now()) {
  return {
    version: 1,
    sessionID: `builder-${now.toString(36)}`,
    targetID: "new-agent",
    messages: [],
    pendingResume: null,
  };
}

export function normalizeBuilderSession(value) {
  if (!value || typeof value !== "object") return null;
  const sessionID = String(value.sessionID ?? "").trim();
  if (!sessionID) return null;
  return {
    version: 1,
    sessionID,
    targetID: String(value.targetID ?? "new-agent").trim() || "new-agent",
    messages: Array.isArray(value.messages) ? value.messages.map(normalizeMessage).filter(Boolean) : [],
    pendingResume: normalizePendingResume(value.pendingResume),
  };
}

function normalizeMessage(message) {
  if (!message || typeof message !== "object") return null;
  return {
    id: String(message.id ?? ""),
    role: message.role === "user" ? "user" : "assistant",
    text: String(message.text ?? ""),
    think: String(message.think ?? ""),
    todos: Array.isArray(message.todos) ? message.todos : [],
    status: ["running", "completed", "failed", "waiting", "stopped"].includes(message.status)
      ? message.status
      : "completed",
    createdAt: finiteNumber(message.createdAt) || Date.now(),
    runID: String(message.runID ?? ""),
  };
}

function normalizePendingResume(value) {
  if (!value || typeof value !== "object") return null;
  const runID = String(value.runID ?? "").trim();
  const replyID = String(value.replyID ?? "").trim();
  if (!runID || !replyID) return null;
  return {
    runID,
    replyID,
    prompt: String(value.prompt ?? ""),
    options: Array.isArray(value.options) ? value.options : [],
  };
}

function finiteNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : 0;
}
