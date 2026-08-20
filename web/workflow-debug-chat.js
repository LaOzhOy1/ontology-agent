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

// findChatDisplaySource resolves which agent node feeds the End node output
// and how the chat window should present that agent's extras. It walks the End
// node's outputs selectors and returns the first agent node's chat_display
// flags, so the final assistant message can attach the think block and the
// todo panel only when the user opted in on that agent node.
export function findChatDisplaySource(nodes = []) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const end = nodes.find((node) => node.type === "end");
  if (!end) return null;
  const outputs = end.config?.outputs ?? end.end_config?.outputs ?? [];
  for (const output of Array.isArray(outputs) ? outputs : []) {
    const selector = Array.isArray(output?.selector) ? output.selector : [];
    const source = byId.get(selector[0]);
    if (source?.type !== "agent") continue;
    const chatDisplay = source.config?.chat_display ?? source.agent_config?.chat_display ?? {};
    return {
      nodeId: source.id,
      think: Boolean(chatDisplay.think),
      todolist: Boolean(chatDisplay.todolist),
    };
  }
  return null;
}

export function workflowReplyText(value) {  if (value === undefined || value === null || value === "") return "";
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
