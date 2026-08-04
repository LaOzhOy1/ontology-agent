const DAY_MS = 24 * 60 * 60 * 1000;

export function runQueryParams(filters = {}, now = new Date()) {
  const params = new URLSearchParams();
  for (const key of ["agent_id", "run_id", "node_id"]) {
    const value = String(filters[key] ?? "").trim();
    if (value) params.set(key, value);
  }
  if (filters.status && filters.status !== "all") params.set("status", filters.status);
  const start = timeRangeStart(filters.time_range, now);
  if (start) params.set("start", start.toISOString());
  if (filters.end) params.set("end", new Date(filters.end).toISOString());
  params.set("page", String(Math.max(1, Number(filters.page) || 1)));
  params.set("page_size", String(Math.min(100, Math.max(1, Number(filters.page_size) || 20))));
  return params;
}

export function timeRangeStart(range, now = new Date()) {
  const current = new Date(now);
  if (!range || range === "all") return null;
  if (range === "today") {
    current.setHours(0, 0, 0, 0);
    return current;
  }
  const days = { "7d": 7, "30d": 30, "90d": 90, "180d": 180, "365d": 365 }[range];
  if (!days) return null;
  return new Date(current.getTime() - days * DAY_MS);
}

export function normalizeRunSummary(value = {}) {
  return {
    run_id: String(value.run_id ?? ""),
    agent_id: String(value.agent_id ?? ""),
    status: normalizeRunStatus(value.status),
    started_at: value.started_at ?? null,
    finished_at: value.finished_at ?? null,
    updated_at: value.updated_at ?? value.finished_at ?? value.started_at ?? null,
    duration_ms: Math.max(0, Number(value.duration_ms) || 0),
    node_count: Math.max(0, Number(value.node_count) || 0),
    failed_node_id: String(value.failed_node_id ?? ""),
    input: value.input,
    output: value.output,
  };
}

export function normalizeRunStatus(status) {
  switch (status) {
    case "completed":
    case "success":
      return "completed";
    case "failed":
    case "error":
      return "failed";
    case "waiting_human":
      return "waiting_human";
    case "started":
    case "running":
      return "running";
    default:
      return "running";
  }
}

export function buildTraceSteps(events = []) {
  const ordered = [...events].sort((left, right) => eventTime(left) - eventTime(right));
  const steps = [];
  for (const event of ordered) {
    if (event.status === "started") {
      steps.push({
        id: `${event.node_id || "node"}-${steps.length + 1}`,
        node_id: String(event.node_id ?? ""),
        node_type: String(event.node_type ?? ""),
        status: "running",
        started_at: event.timestamp ?? null,
        finished_at: null,
        duration_ms: 0,
        input: event.input,
        output: undefined,
        process: undefined,
        error: "",
      });
      continue;
    }
    let step = [...steps].reverse().find((candidate) => candidate.node_id === event.node_id && !candidate.finished_at);
    if (!step) {
      const timestamp = eventTime(event);
      const duration = Math.max(0, Number(event.duration_ms) || 0);
      step = {
        id: `${event.node_id || "node"}-${steps.length + 1}`,
        node_id: String(event.node_id ?? ""),
        node_type: String(event.node_type ?? ""),
        status: normalizeRunStatus(event.status),
        started_at: timestamp ? new Date(timestamp - duration).toISOString() : null,
        finished_at: null,
        duration_ms: duration,
        input: event.input,
        output: undefined,
        process: undefined,
        error: "",
      };
      steps.push(step);
    }
    step.status = normalizeRunStatus(event.status);
    step.finished_at = event.timestamp ?? null;
    step.duration_ms = Math.max(0, Number(event.duration_ms) || elapsedMilliseconds(step.started_at, step.finished_at));
    if (step.input === undefined && event.input !== undefined) step.input = event.input;
    step.output = event.output;
    step.process = event.process;
    step.error = String(event.error ?? "");
  }
  return steps;
}

export function formatDuration(milliseconds) {
  const value = Math.max(0, Number(milliseconds) || 0);
  if (value < 1000) return `${Math.round(value)} ms`;
  if (value < 60_000) return `${(value / 1000).toFixed(value < 10_000 ? 2 : 1)} s`;
  const minutes = Math.floor(value / 60_000);
  const seconds = Math.round((value % 60_000) / 1000);
  return `${minutes}m ${seconds}s`;
}

export function displayJSON(value) {
  if (value === undefined) return "—";
  if (typeof value === "string") return value;
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

function eventTime(event) {
  const value = new Date(event?.timestamp ?? 0).getTime();
  return Number.isFinite(value) ? value : 0;
}

function elapsedMilliseconds(start, end) {
  const value = new Date(end ?? 0).getTime() - new Date(start ?? 0).getTime();
  return Number.isFinite(value) ? Math.max(0, value) : 0;
}
