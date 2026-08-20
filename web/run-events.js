export function normalizeRunEvent(event) {
  return {
    run_id: event.run_id ?? event.runId ?? "backend-run",
    node_id: event.node_id ?? event.nodeId,
    node_type: event.node_type ?? event.nodeType,
    type: event.type ?? event.event ?? "node_event",
    status: normalizeStatus(event.status ?? event.type),
    duration_ms: event.duration_ms ?? event.durationMs ?? 0,
    input_json: event.input_json ?? event.input ?? null,
    output_json: event.output_json ?? event.output ?? null,
    process: event.process ?? event.process_data ?? null,
    delta: event.delta ?? event.text_delta ?? "",
    todos: Array.isArray(event.todos) ? event.todos : null,
    error: event.error ?? event.error_message ?? "",
    timestamp: event.timestamp ?? new Date().toISOString(),
    source: "backend-sse",
    raw: event,
  };
}

export function applyNodeTextDelta(record, event) {
  return updateNodeStreamingOutput(record, event, event.delta ?? "", false);
}

export function resetNodeTextStream(record, event) {
  return updateNodeStreamingOutput(record, event, "", true);
}

// applyNodeTodoSnapshot records the latest todo list an agent node reported via
// a todo_update SSE event. Snapshots replace, never merge: every event carries
// the full list. Items are stored as { title, status } with the raw status
// preserved; the todo panel view model tolerates unknown statuses.
export function applyNodeTodoSnapshot(record, todos) {
  if (!record || !Array.isArray(todos)) return record ?? null;
  return {
    ...record,
    todos: todos.map((todo) => ({
      title: String(todo?.title ?? ""),
      status: String(todo?.status ?? "").toLowerCase(),
    })),
  };
}

export function normalizeStatus(value) {
  const text = String(value ?? "").toLowerCase();
  if (text.includes("waiting_human") || text.includes("waiting")) return "waiting_human";
  if (text.includes("start") || text.includes("running")) return "running";
  if (text.includes("fail") || text.includes("error")) return "failed";
  if (text.includes("complete") || text.includes("end") || text.includes("success")) return "success";
  return "running";
}

function updateNodeStreamingOutput(record, event, delta, reset) {
  if (!event.node_id || event.node_id === "workflow") return record ?? null;
  const next = record
    ? { ...record }
    : {
        runId: event.run_id,
        nodeId: event.node_id,
        nodeType: event.node_type,
        status: "running",
        startedAt: event.timestamp,
        finishedAt: null,
        durationMs: 0,
        input: event.input_json,
        output: null,
        error: "",
        process: null,
        source: event.source,
        events: [],
      };
  const existingOutput = next.output && typeof next.output === "object" && !Array.isArray(next.output)
    ? next.output
    : {};
  const previousText = reset
    ? ""
    : typeof existingOutput.text === "string"
      ? existingOutput.text
      : typeof next.output === "string"
        ? next.output
        : "";
  next.runId = event.run_id ?? next.runId;
  next.nodeType = event.node_type ?? next.nodeType;
  next.status = "running";
  next.finishedAt = null;
  next.source = event.source ?? next.source;
  next.output = { ...existingOutput, text: `${previousText}${delta}` };
  return next;
}
