// Pure workflow mutations used by the canvas and inspector actions.
export function removeNodeFromWorkflow(nodes = [], edges = [], nodeID = "") {
  const index = nodes.findIndex((node) => node.id === nodeID);
  if (index < 0) return { nodes, edges, removed: null, removedEdgeCount: 0, nextSelectedNodeId: null };

  const removed = nodes[index];
  const nextNodes = nodes.filter((node) => node.id !== nodeID);
  const nextEdges = edges.filter((edge) => edge.source !== nodeID && edge.target !== nodeID);
  const nextSelectedNode = nextNodes[index] ?? nextNodes[index - 1] ?? null;
  return {
    nodes: nextNodes,
    edges: nextEdges,
    removed,
    removedEdgeCount: edges.length - nextEdges.length,
    nextSelectedNodeId: nextSelectedNode?.id ?? null,
  };
}
