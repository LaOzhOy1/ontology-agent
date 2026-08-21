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
      throw new Error(apiErrorMessage(payload, `HTTP ${response.status}`));
    }
    return response.json();
  }

  async function requestNoContent(url, requestOptions) {
    const response = await fetchAPI(url, requestOptions);
    if (!response.ok) {
      const payload = await response.json().catch(() => ({}));
      throw new Error(apiErrorMessage(payload, `HTTP ${response.status}`));
    }
  }

  async function requestEventStream(url, payload, options = {}) {
    const headers = authHeaders({ Accept: "text/event-stream", "Content-Type": "application/json" }, apiKey);
    if (options.requestID) headers["X-Request-ID"] = options.requestID;
    const response = await fetchAPI(url, {
      method: "POST",
      headers,
      body: JSON.stringify(payload),
      signal: options.signal,
    });
    if (!response.ok) {
      const payload = await response.json().catch(() => ({}));
      throw new Error(apiErrorMessage(payload, `SSE request failed: HTTP ${response.status}`));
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
    createChat: (agentID, title = "") =>
      requestJSON(`${baseURL}/chats`, {
        method: "POST",
        headers: { ...jsonHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({
          agent_id: agentID,
          title: title || undefined,
        }),
      }),
    listChats: (query = {}) => {
      const search = conversationQuery(query);
      return requestJSON(`${baseURL}/chats${search}`, { headers: jsonHeaders });
    },
    getChat: (chatID) =>
      requestJSON(`${baseURL}/chats/${encodeURIComponent(chatID)}`, { headers: jsonHeaders }),
    listChatMessages: (chatID, query = {}) => {
      const search = conversationQuery(query, "before");
      return requestJSON(
        `${baseURL}/chats/${encodeURIComponent(chatID)}/messages${search}`,
        { headers: jsonHeaders },
      );
    },
    archiveChat: (chatID) =>
      requestNoContent(`${baseURL}/chats/${encodeURIComponent(chatID)}`, {
        method: "DELETE",
        headers: jsonHeaders,
      }),
    sendChatMessage: (chatID, content, clientRequestID, variables = {}, options = {}) =>
      requestEventStream(
        `${baseURL}/chats/${encodeURIComponent(chatID)}/messages`,
        {
          content,
          client_request_id: clientRequestID,
          variables: Object.keys(variables).length ? variables : undefined,
        },
        { ...options, requestID: clientRequestID },
      ),
    resumeChatRun: (chatID, runID, humanInput, option, options = {}) =>
      requestEventStream(
        `${baseURL}/chats/${encodeURIComponent(chatID)}/runs/${encodeURIComponent(runID)}/resume`,
        { human_input: humanInput, option },
        { ...options, requestID: runID },
      ),
    createBuilderThread: (targetAgentID = "", title = "") =>
      requestJSON(`${baseURL}/builder/threads`, {
        method: "POST",
        headers: { ...jsonHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({
          target_agent_id: targetAgentID || undefined,
          title: title || undefined,
        }),
      }),
    listBuilderThreads: (query = {}) => {
      const search = conversationQuery(query);
      return requestJSON(`${baseURL}/builder/threads${search}`, { headers: jsonHeaders });
    },
    getBuilderThread: (threadID) =>
      requestJSON(`${baseURL}/builder/threads/${encodeURIComponent(threadID)}`, { headers: jsonHeaders }),
    listBuilderTurns: (threadID, query = {}) => {
      const search = conversationQuery(query, "before");
      return requestJSON(
        `${baseURL}/builder/threads/${encodeURIComponent(threadID)}/turns${search}`,
        { headers: jsonHeaders },
      );
    },
    archiveBuilderThread: (threadID) =>
      requestNoContent(`${baseURL}/builder/threads/${encodeURIComponent(threadID)}`, {
        method: "DELETE",
        headers: jsonHeaders,
      }),
    sendBuilderMessage: (threadID, content, clientRequestID, ontologyID = "", options = {}) =>
      requestEventStream(
        `${baseURL}/builder/threads/${encodeURIComponent(threadID)}/messages`,
        {
          content,
          client_request_id: clientRequestID,
          ontology_id: ontologyID || undefined,
        },
        { ...options, requestID: clientRequestID },
      ),
    resumeBuilderRun: (threadID, runID, humanInput, option, options = {}) =>
      requestEventStream(
        `${baseURL}/builder/threads/${encodeURIComponent(threadID)}/runs/${encodeURIComponent(runID)}/resume`,
        { human_input: humanInput, option },
        { ...options, requestID: runID },
      ),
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

function conversationQuery(values, cursorKey = "cursor") {
  const query = new URLSearchParams();
  if (values.status) query.set("status", values.status);
  if (values[cursorKey]) query.set(cursorKey, values[cursorKey]);
  if (values.limit) query.set("limit", String(values.limit));
  const text = query.toString();
  return text ? `?${text}` : "";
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

function apiErrorMessage(payload, fallback) {
  if (typeof payload?.error === "string" && payload.error) return payload.error;
  if (typeof payload?.error?.message === "string" && payload.error.message) return payload.error.message;
  return fallback;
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
