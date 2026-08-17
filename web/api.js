export function createAPI(baseURL, apiKey) {
  const jsonHeaders = { "X-API-Key": apiKey, Accept: "application/json" };
  return {
    listAgents: () => requestJSON(`${baseURL}/agents`, { headers: jsonHeaders }),
    listModelProviders: () => requestJSON(`${baseURL}/model-providers`, { headers: jsonHeaders }),
    getUICatalog: () => requestJSON(`${baseURL}/ui-catalog`, { headers: jsonHeaders }),
    debugTool: (tool, arguments_, options = {}) => requestJSON(`${baseURL}/tools/debug`, {
      method: "POST",
      headers: { ...jsonHeaders, "Content-Type": "application/json" },
      body: JSON.stringify({
        tool,
        arguments: arguments_,
        agent_id: options.agentID,
        session_id: options.sessionID,
        ontology: options.ontology,
        mapping: options.mapping,
      }),
    }),
    listRuns: (query = new URLSearchParams()) => {
      const search = query.toString();
      return requestJSON(`${baseURL}/logs/runs${search ? `?${search}` : ""}`, { headers: jsonHeaders });
    },
    getRun: (runID) => requestJSON(`${baseURL}/logs/runs/${encodeURIComponent(runID)}`, { headers: jsonHeaders }),
    getAgentDraft: (agentID) => requestJSON(`${baseURL}/agents/${encodeURIComponent(agentID)}/draft`, { headers: jsonHeaders }),
    saveAgentDraft: (agentID, definition) =>
      requestJSON(`${baseURL}/agents/${encodeURIComponent(agentID)}/draft`, {
        method: "POST",
        headers: { ...jsonHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({ definition }),
      }),
    publishAgent: (agentID) =>
      requestJSON(`${baseURL}/agents/${encodeURIComponent(agentID)}/publish`, { method: "POST", headers: jsonHeaders }),
    streamRun(agentID, nodeID, input, sessionID, inputOverrides) {
      const path = nodeID
        ? `/agents/${encodeURIComponent(agentID)}/nodes/${encodeURIComponent(nodeID)}/run`
        : `/agents/${encodeURIComponent(agentID)}/run`;
      return requestEventStream(
        `${baseURL}${path}`,
        {
          input: input === "" ? "debug" : input,
          session_id: sessionID || undefined,
          input_overrides: hasOverrides(inputOverrides) ? inputOverrides : undefined,
        },
        apiKey,
      );
    },
    streamDraftRun(agentID, nodeID, input, sessionID, inputOverrides) {
      const path = nodeID
        ? `/agents/${encodeURIComponent(agentID)}/draft/nodes/${encodeURIComponent(nodeID)}/run`
        : `/agents/${encodeURIComponent(agentID)}/draft/run`;
      return requestEventStream(
        `${baseURL}${path}`,
        {
          input: input === "" ? "debug" : input,
          session_id: sessionID || undefined,
          input_overrides: hasOverrides(inputOverrides) ? inputOverrides : undefined,
        },
        apiKey,
      );
    },
    resumeRun: (runID, humanInput, option) =>
      requestEventStream(`${baseURL}/runs/${encodeURIComponent(runID)}/resume`, { human_input: humanInput, option }, apiKey),
    listRules: () => requestJSON(`${baseURL}/rules`, { headers: jsonHeaders }),
    getRule: (ruleID) => requestJSON(`${baseURL}/rules/${encodeURIComponent(ruleID)}`, { headers: jsonHeaders }),
    createRule: (rule) =>
      requestJSON(`${baseURL}/rules`, {
        method: "POST",
        headers: { ...jsonHeaders, "Content-Type": "application/json" },
        body: JSON.stringify(rule),
      }),
    updateRule: (ruleID, rule) =>
      requestJSON(`${baseURL}/rules/${encodeURIComponent(ruleID)}`, {
        method: "PUT",
        headers: { ...jsonHeaders, "Content-Type": "application/json" },
        body: JSON.stringify(rule),
      }),
    deleteRule: (ruleID) =>
      requestNoContent(`${baseURL}/rules/${encodeURIComponent(ruleID)}`, { method: "DELETE", headers: jsonHeaders }),
    toggleRule: (ruleID) =>
      requestJSON(`${baseURL}/rules/${encodeURIComponent(ruleID)}/toggle`, { method: "POST", headers: jsonHeaders }),
    previewRule: (rule, ontologyID) =>
      requestJSON(`${baseURL}/rules/preview`, {
        method: "POST",
        headers: { ...jsonHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({ rule, ontology_id: ontologyID }),
      }),
    getOntologyArtifacts: (ontologyID, options = {}) =>
      requestJSON(`${baseURL}/ontologies/${encodeURIComponent(ontologyID)}/artifacts${ontologyQuery(options)}`, { headers: jsonHeaders }),
    getOntologyCapabilities: (ontologyID, options = {}) =>
      requestJSON(`${baseURL}/ontologies/${encodeURIComponent(ontologyID)}/capabilities${ontologyQuery(options)}`, { headers: jsonHeaders }),
  };
}

function ontologyQuery({ namespace, version, applyRules } = {}) {
  const query = new URLSearchParams();
  if (namespace) query.set("namespace", namespace);
  if (version) query.set("version", version);
  if (applyRules) query.set("apply_rules", "true");
  const text = query.toString();
  return text ? `?${text}` : "";
}

function hasOverrides(overrides) {
  return Boolean(overrides) && Object.keys(overrides).length > 0;
}

export async function consumeEventStream(response, onEvent) {
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buffer += decoder.decode(value, { stream: true });
    const chunks = buffer.split("\n\n");
    buffer = chunks.pop() ?? "";
    for (const chunk of chunks) {
      const event = parseSseChunk(chunk);
      if (event) onEvent(event);
    }
  }
}

async function requestJSON(url, options) {
  const response = await fetch(url, options);
  if (!response.ok) {
    const payload = await response.json().catch(() => ({}));
    throw new Error(payload.error ?? `HTTP ${response.status}`);
  }
  return response.json();
}

async function requestNoContent(url, options) {
  const response = await fetch(url, options);
  if (!response.ok) {
    const payload = await response.json().catch(() => ({}));
    throw new Error(payload.error ?? `HTTP ${response.status}`);
  }
}

async function requestEventStream(url, payload, apiKey) {
  const response = await fetch(url, {
    method: "POST",
    headers: { Accept: "text/event-stream", "Content-Type": "application/json", "X-API-Key": apiKey },
    body: JSON.stringify(payload),
  });
  if (!response.ok) {
    const payload = await response.json().catch(() => ({}));
    throw new Error(payload.error ?? `SSE request failed: HTTP ${response.status}`);
  }
  if (!response.body) throw new Error("SSE request failed: empty response body");
  return response;
}

function parseSseChunk(chunk) {
  const dataLines = chunk
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line.startsWith("data:"))
    .map((line) => line.slice(5).trim());
  if (!dataLines.length) return null;
  const data = dataLines.join("\n");
  if (data === "[DONE]") return null;
  try {
    return JSON.parse(data);
  } catch {
    return { type: "message", status: "running", message: data };
  }
}
