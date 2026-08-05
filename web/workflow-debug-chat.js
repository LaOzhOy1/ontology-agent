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
