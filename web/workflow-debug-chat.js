export function countCompletedWorkflowNodes(timeline = []) {
  return new Set(
    timeline
      .filter((event) => event.node_id && event.node_id !== "workflow" && event.status !== "running")
      .map((event) => event.node_id),
  ).size;
}

export function findWorkflowEndOutput(timeline = [], nodes = []) {
  const nodeTypes = new Map(nodes.map((node) => [node.id, node.type]));
  const completed = [...timeline].reverse().find((event) =>
    event.status === "success"
      && (event.node_type === "end" || nodeTypes.get(event.node_id) === "end"),
  );
  if (!completed || completed.output_json === undefined || completed.output_json === null) {
    return { found: false, value: null };
  }
  return { found: true, value: completed.output_json };
}

export function workflowReplyText(value) {
  if (value === undefined || value === null || value === "") return "";
  if (typeof value === "string") return value;
  if (typeof value !== "object") return String(value);
  for (const key of ["output", "answer", "text", "result"]) {
    const nested = value[key];
    if (typeof nested === "string" && nested.trim() !== "") return nested;
  }
  return JSON.stringify(value, null, 2);
}

// Incremental model text is a valid preview only for the canonical linear
// Trigger -> Agent -> End chatflow. Every richer topology waits for the
// completed End event so nested or transformed output cannot leak into chat.
export function findStreamingReplyNode(nodes = [], edges = []) {
  if (nodes.length !== 3 || edges.length !== 2) return null;
  const trigger = nodes.find((node) => node.type === "trigger");
  const agent = nodes.find((node) => node.type === "agent");
  const end = nodes.find((node) => node.type === "end");
  if (!trigger || !agent || !end) return null;
  const connections = new Set(edges.map((edge) => `${edge.source}->${edge.target}`));
  return connections.has(`${trigger.id}->${agent.id}`) && connections.has(`${agent.id}->${end.id}`)
    ? agent.id
    : null;
}
