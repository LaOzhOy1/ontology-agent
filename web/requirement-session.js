export const REQUIREMENT_WATCHDOG_MS = 10 * 60 * 1000;

export function normalizeRequirementSession(value) {
  if (!value || typeof value !== "object") return null;
  const agentId = String(value.agentId ?? "").trim();
  if (!agentId) return null;
  const status = ["running", "completed", "failed", "stopped", "timed_out"].includes(value.status)
    ? value.status
    : "stopped";
  return {
    version: 1,
    agentId,
    sessionId: String(value.sessionId ?? ""),
    runId: String(value.runId ?? ""),
    status,
    startedAt: finiteNumber(value.startedAt),
    deadlineAt: finiteNumber(value.deadlineAt),
    messages: Array.isArray(value.messages) ? value.messages.map(normalizeMessage).filter(Boolean) : [],
  };
}

export function requirementSessionExpired(session, now = Date.now()) {
  return Boolean(session?.status === "running" && session.deadlineAt > 0 && now >= session.deadlineAt);
}

export function requirementSessionLocksEditor(session) {
  return session?.status === "running";
}

export function createRequirementSession(agentId, sessionId, now = Date.now()) {
  return {
    version: 1,
    agentId: String(agentId),
    sessionId: String(sessionId),
    runId: "",
    status: "running",
    startedAt: now,
    deadlineAt: now + REQUIREMENT_WATCHDOG_MS,
    messages: [],
  };
}

function normalizeMessage(message) {
  if (!message || typeof message !== "object") return null;
  return {
    id: String(message.id ?? ""),
    role: message.role === "user" ? "user" : "assistant",
    channel: "requirement",
    content: message.content ?? "",
    think: String(message.think ?? ""),
    contentKey: String(message.contentKey ?? ""),
    contentValues: message.contentValues && typeof message.contentValues === "object" ? message.contentValues : {},
    status: ["running", "completed", "failed", "waiting"].includes(message.status) ? message.status : "completed",
    createdAt: finiteNumber(message.createdAt) || Date.now(),
    nodeCount: finiteNumber(message.nodeCount),
    runId: String(message.runId ?? ""),
    todos: Array.isArray(message.todos) ? message.todos : [],
  };
}

function finiteNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : 0;
}
