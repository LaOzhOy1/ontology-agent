export const DEMO_MODE_STORAGE_KEY = "ontoagent.demo.mode";

export function demoModeEnabled(storage) {
  return storage?.getItem(DEMO_MODE_STORAGE_KEY) === "true";
}

export function successfulBackendRun(events, backendCompleted, waitingForHuman = false) {
  if (!backendCompleted || waitingForHuman || !events.length) return false;
  return events.every((event) => event.source === "backend-sse" && event.status !== "failed");
}
