import { defaultModelID, defaultProviderID, reconcileAgentModelConfig } from "./model-providers.js";

export function normalizeAgentConfig(config) {
  const normalized = {
    provider: config.provider ?? defaultProviderID(),
    model_id: config.model_id ?? "",
    system_prompt: config.system_prompt ?? "",
    temperature: typeof config.temperature === "number" ? config.temperature : 0.3,
    skill_ids: Array.isArray(config.skill_ids) ? config.skill_ids : [],
    mcp_server_ids: Array.isArray(config.mcp_server_ids) ? config.mcp_server_ids : [],
    hitl: Boolean(config.hitl),
  };
  return reconcileAgentModelConfig(normalized);
}

export function layeredLayout(nodes, edges) {
  const successors = new Map(nodes.map((node) => [node.id, []]));
  const indegree = new Map(nodes.map((node) => [node.id, 0]));
  for (const edge of edges) {
    if (successors.has(edge.source)) successors.get(edge.source).push(edge.target);
    indegree.set(edge.target, (indegree.get(edge.target) ?? 0) + 1);
  }
  const depth = new Map(nodes.map((node) => [node.id, 0]));
  const queue = nodes.filter((node) => (indegree.get(node.id) ?? 0) === 0).map((node) => node.id);
  const remaining = new Map(indegree);
  while (queue.length) {
    const current = queue.shift();
    for (const next of successors.get(current) ?? []) {
      depth.set(next, Math.max(depth.get(next) ?? 0, (depth.get(current) ?? 0) + 1));
      remaining.set(next, (remaining.get(next) ?? 0) - 1);
      if (remaining.get(next) === 0) queue.push(next);
    }
  }
  const perLayer = new Map();
  const positions = {};
  for (const node of nodes) {
    const layer = depth.get(node.id) ?? 0;
    const row = perLayer.get(layer) ?? 0;
    perLayer.set(layer, row + 1);
    positions[node.id] = { x: 60 + layer * 250, y: 60 + row * 150 };
  }
  return positions;
}

export function draftPayload(state) {
  return {
    agent_id: state.agentId,
    agent_name: state.agentName,
    session_id: state.sessionId,
    dsl: {
      id: state.agentId,
      execution: { failure_strategy: state.failureStrategy ?? "fail_fast" },
      nodes: state.nodes.map(toDslNode),
      edges: state.edges.map((edge) => ({ from: edge.source, to: edge.target })),
    },
  };
}

export function toDslNode(node) {
  if (node.type !== "agent") {
    return {
      id: node.id,
      type: node.type,
      position: { x: Math.round(node.x), y: Math.round(node.y) },
      config: {},
    };
  }
  const config = {
    provider: node.config.provider,
    model_id: node.config.model_id,
    system_prompt: node.config.system_prompt,
    temperature: node.config.temperature,
    skill_ids: node.config.skill_ids ?? [],
  };
  if ((node.config.mcp_server_ids ?? []).length) config.mcp_server_ids = node.config.mcp_server_ids;
  if (node.config.hitl) config.hitl = true;
  return {
    id: node.id,
    type: node.type,
    position: { x: Math.round(node.x), y: Math.round(node.y) },
    config,
  };
}

export async function contentHash(value) {
  const stable = stableStringify(value);
  if (window.crypto?.subtle) {
    const bytes = new TextEncoder().encode(stable);
    const digest = await crypto.subtle.digest("SHA-256", bytes);
    return [...new Uint8Array(digest)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
  }
  let hash = 0;
  for (let index = 0; index < stable.length; index += 1) hash = (hash * 31 + stable.charCodeAt(index)) >>> 0;
  return hash.toString(16);
}

export function normalizeState(nextState) {
  if (!nextState.agentId || nextState.agentId === "demo") nextState.agentId = "demo-agent";
  if (!("sessionId" in nextState)) nextState.sessionId = "session-a";
  if (!("debugInput" in nextState)) nextState.debugInput = "hello";
  if (!("failureStrategy" in nextState)) nextState.failureStrategy = "fail_fast";
  for (const node of nextState.nodes ?? []) {
    if (node.type !== "agent") continue;
    if (node.config.provider === "claude") node.config.provider = "anthropic";
    if (!node.config.provider) node.config.provider = defaultProviderID();
    if (!node.config.model_id && node.config.model) node.config.model_id = node.config.model;
    if (!node.config.model_id) node.config.model_id = defaultModelID(node.config.provider);
    if (!Array.isArray(node.config.skill_ids)) node.config.skill_ids = [];
    if (!Array.isArray(node.config.mcp_server_ids)) node.config.mcp_server_ids = [];
    if (typeof node.config.hitl !== "boolean") node.config.hitl = false;
    delete node.config.model;
  }
}

function stableStringify(value) {
  if (Array.isArray(value)) return `[${value.map(stableStringify).join(",")}]`;
  if (value && typeof value === "object") {
    return `{${Object.keys(value)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${stableStringify(value[key])}`)
      .join(",")}}`;
  }
  return JSON.stringify(value);
}
