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
    error: event.error ?? event.error_message ?? "",
    timestamp: event.timestamp ?? new Date().toISOString(),
    source: "backend-sse",
    raw: event,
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
