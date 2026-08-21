export const BUILDER_SESSION_STORAGE_KEY = "ontoagent.builder.session";

export function createBuilderSession(now = Date.now()) {
  return {
    version: 2,
    threadID: "",
    targetID: "new-agent",
    inputDraft: "",
    createdAt: now,
  };
}

export function normalizeBuilderSession(value) {
  if (!value || typeof value !== "object") return null;
  return {
    version: 2,
    threadID: String(value.threadID ?? "").trim(),
    targetID: String(value.targetID ?? "new-agent").trim() || "new-agent",
    inputDraft: String(value.inputDraft ?? ""),
    createdAt: finiteNumber(value.createdAt) || Date.now(),
  };
}

function finiteNumber(value) {
  const number = Number(value);
  return Number.isFinite(number) ? number : 0;
}
