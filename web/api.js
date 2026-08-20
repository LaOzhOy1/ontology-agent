export function createAPI(baseURL, apiKey, options = {}) {
  // Deployed mode: the app runs behind the AlitaSense Manager gateway, which
  // authenticates via the session cookie and injects the user JWT — the
  // frontend must not send API keys and must include credentials.
  const deployed = Boolean(options.deployed);
  const onUnauthorized = typeof options.onUnauthorized === "function" ? options.onUnauthorized : redirectToManagerLogin;
  const authHeaders = (headers, key) => (deployed ? headers : { "X-API-Key": key, ...headers });
  const jsonHeaders = authHeaders({ Accept: "application/json" }, apiKey);
  // The browser never reaches the internal ontology service directly. Agent
  // service routes under /api authenticate and proxy these requests.
  const ontologyBaseURL = baseURL.endsWith("/api") ? baseURL : `${baseURL}/api`;
  const ontologyHeaders = jsonHeaders;
  const ontologyJSONHeaders = { ...ontologyHeaders, "Content-Type": "application/json" };

  async function fetchAPI(url, requestOptions = {}) {
    const response = await fetch(url, deployed ? { ...requestOptions, credentials: "include" } : requestOptions);
    if (deployed && response.status === 401) {
      onUnauthorized();
      throw new Error("HTTP 401");
    }
    return response;
  }

  async function requestJSON(url, requestOptions) {
    const response = await fetchAPI(url, requestOptions);
    if (!response.ok) {
      const payload = await response.json().catch(() => ({}));
      throw new Error(payload.error ?? `HTTP ${response.status}`);
    }
    return response.json();
  }

  async function requestNoContent(url, requestOptions) {
    const response = await fetchAPI(url, requestOptions);
    if (!response.ok) {
      const payload = await response.json().catch(() => ({}));
      throw new Error(payload.error ?? `HTTP ${response.status}`);
    }
  }

  async function requestEventStream(url, payload, options = {}) {
    const response = await fetchAPI(url, {
      method: "POST",
      headers: authHeaders({ Accept: "text/event-stream", "Content-Type": "application/json" }, apiKey),
      body: JSON.stringify(payload),
      signal: options.signal,
    });
    if (!response.ok) {
      const payload = await response.json().catch(() => ({}));
      throw new Error(payload.error ?? `SSE request failed: HTTP ${response.status}`);
    }
    if (!response.body) throw new Error("SSE request failed: empty response body");
    return response;
  }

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
        ...(options.serverID ? { server_id: options.serverID } : {}),
        ...(options.binding ? { ontology_binding: options.binding } : {}),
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
    streamRun(agentID, nodeID, input, sessionID, inputOverrides, options = {}) {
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
        options,
      );
    },
    streamDraftRun(agentID, nodeID, input, sessionID, inputOverrides, options = {}) {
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
        options,
      );
    },
    resumeRun: (runID, humanInput, option, options = {}) =>
      requestEventStream(
        `${baseURL}/runs/${encodeURIComponent(runID)}/resume`,
        { human_input: humanInput, option },
        options,
      ),
    listOntologies: (namespace = "") =>
      requestJSON(`${ontologyBaseURL}/ontologies${namespace ? `?namespace=${encodeURIComponent(namespace)}` : ""}`, { headers: ontologyHeaders }),
    listRules: () => requestJSON(`${ontologyBaseURL}/rules`, { headers: ontologyHeaders }),
    getRule: (ruleID) => requestJSON(`${ontologyBaseURL}/rules/${encodeURIComponent(ruleID)}`, { headers: ontologyHeaders }),
    createRule: (rule) =>
      requestJSON(`${ontologyBaseURL}/rules`, {
        method: "POST",
        headers: ontologyJSONHeaders,
        body: JSON.stringify(rule),
      }),
    updateRule: (ruleID, rule) =>
      requestJSON(`${ontologyBaseURL}/rules/${encodeURIComponent(ruleID)}`, {
        method: "PUT",
        headers: ontologyJSONHeaders,
        body: JSON.stringify(rule),
      }),
    deleteRule: (ruleID) =>
      requestNoContent(`${ontologyBaseURL}/rules/${encodeURIComponent(ruleID)}`, { method: "DELETE", headers: ontologyHeaders }),
    toggleRule: (ruleID) =>
      requestJSON(`${ontologyBaseURL}/rules/${encodeURIComponent(ruleID)}/toggle`, { method: "POST", headers: ontologyHeaders }),
    previewRule: (rule, ontologyID) =>
      requestJSON(`${ontologyBaseURL}/rules/preview`, {
        method: "POST",
        headers: ontologyJSONHeaders,
        body: JSON.stringify({ rule, ontology_id: ontologyID }),
      }),
    getOntologyArtifacts: (ontologyID, options = {}) =>
      requestJSON(`${ontologyBaseURL}/ontologies/${encodeURIComponent(ontologyID)}/artifacts${ontologyQuery(options)}`, { headers: ontologyHeaders }),
    getOntologyCapabilities: (ontologyID, options = {}) =>
      requestJSON(`${ontologyBaseURL}/ontologies/${encodeURIComponent(ontologyID)}/capabilities${ontologyQuery(options)}`, { headers: ontologyHeaders }),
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

function redirectToManagerLogin() {
  if (typeof window !== "undefined") window.location.href = "/";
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
