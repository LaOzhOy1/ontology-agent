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

// findChatDisplaySource resolves how the chat window presents the final
// assistant message. The display flags live on the End node itself
// (end_config.chat_display — the End node owns the chat surface); the source
// agent located through the End outputs selectors only decides whose think
// buffer and todo list are shown. Returns null when the End node opted into
// nothing or no agent feeds its outputs.
export function findChatDisplaySource(nodes = []) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const end = nodes.find((node) => node.type === "end");
  if (!end) return null;
  const chatDisplay = end.config?.chat_display ?? end.end_config?.chat_display ?? {};
  const think = Boolean(chatDisplay.think);
  const todolist = Boolean(chatDisplay.todolist);
  if (!think && !todolist) return null;
  const outputs = end.config?.outputs ?? end.end_config?.outputs ?? [];
  for (const output of Array.isArray(outputs) ? outputs : []) {
    const selector = Array.isArray(output?.selector) ? output.selector : [];
    const source = byId.get(selector[0]);
    if (source?.type !== "agent") continue;
    return { nodeId: source.id, think, todolist };
  }
  return null;
}

// isPinnedToBottom reports whether a scroll container sits at (or near) its
// bottom, so streaming updates only auto-scroll when the user has not
// scrolled up to read earlier fragments.
export function isPinnedToBottom(scrollTop, clientHeight, scrollHeight, threshold = 24) {
  return scrollHeight - scrollTop - clientHeight <= threshold;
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

// findStreamingReplyNode resolves which agent node's model text is a valid
// live preview of the final reply: the agent that feeds the End node, either
// directly (end <- agent) or through a variable_aggregator (end <- merge <-
// agent, e.g. result_merge). Walking upstream from End keeps non-linear
// topologies (safety checks, parallel branches) streamable as long as the
// agent's text is what reaches the End output; graphs where End is fed by
// anything else wait for the completed End event so transformed output cannot
// leak into chat.
export function findStreamingReplyNode(nodes = [], edges = []) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const end = nodes.find((node) => node.type === "end");
  if (!end) return null;
  const incoming = new Map();
  for (const edge of edges) {
    if (!incoming.has(edge.target)) incoming.set(edge.target, []);
    incoming.get(edge.target).push(edge.source);
  }
  const queue = [end.id];
  const visited = new Set(queue);
  while (queue.length > 0) {
    const current = queue.shift();
    for (const sourceId of incoming.get(current) ?? []) {
      if (visited.has(sourceId)) continue;
      visited.add(sourceId);
      const source = byId.get(sourceId);
      if (!source) continue;
      if (source.type === "agent") return source.id;
      if (source.type === "variable_aggregator") queue.push(source.id);
    }
  }
  return null;
}
