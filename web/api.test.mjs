import assert from "node:assert/strict";
import test from "node:test";

import { createAPI } from "./api.js";

test("draft debug uses dedicated workflow and node routes", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return new Response("data: [DONE]\n\n", { status: 200 });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await api.streamDraftRun("agent a", "", "hello", "session-a");
    await api.streamDraftRun("agent a", "node/1", { value: 1 }, "session-a");
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].url, "http://127.0.0.1:8080/agents/agent%20a/draft/run");
  assert.equal(requests[1].url, "http://127.0.0.1:8080/agents/agent%20a/draft/nodes/node%2F1/run");
  assert.equal(requests[0].options.headers["X-API-Key"], "test-key");
});

test("SSE errors preserve the backend message", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(JSON.stringify({ error: "deepseek rejected model" }), {
    status: 400,
    headers: { "Content-Type": "application/json" },
  });
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await assert.rejects(
      () => api.streamDraftRun("demo-agent", "agent", "hello", "session-a"),
      /deepseek rejected model/,
    );
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("streaming run forwards the abort signal", async () => {
  const controller = new AbortController();
  let requestSignal = null;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (_url, options) => {
    requestSignal = options.signal;
    return new Response("data: [DONE]\n\n", { status: 200 });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await api.streamRun("agent-builder", "", "change it", "builder-session", null, {
      signal: controller.signal,
    });
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requestSignal, controller.signal);
});

test("resume run forwards the abort signal", async () => {
  const controller = new AbortController();
  let requestSignal = null;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (_url, options) => {
    requestSignal = options.signal;
    return new Response("data: [DONE]\n\n", { status: 200 });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await api.resumeRun("run-a", "approved", undefined, { signal: controller.signal });
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requestSignal, controller.signal);
});

test("Builder Thread API uses durable conversation routes", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    const streaming = options?.headers?.Accept === "text/event-stream";
    return new Response(streaming ? "data: [DONE]\n\n" : JSON.stringify({ threads: [], turns: [] }), {
      status: 200,
      headers: { "Content-Type": streaming ? "text/event-stream" : "application/json" },
    });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await api.createBuilderThread("agent/a", "Builder");
    await api.listBuilderThreads({ status: "active", cursor: "next/value", limit: 20 });
    await api.listBuilderTurns("thread/a", { before: "older/value", limit: 50 });
    await api.sendBuilderMessage("thread/a", "build it", "request-1", "ontology-1");
    await api.resumeBuilderRun("thread/a", "run/a", "approved", { id: "yes" });
    await api.archiveBuilderThread("thread/a");
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].url, "http://127.0.0.1:8080/builder/threads");
  assert.deepEqual(JSON.parse(requests[0].options.body), {
    target_agent_id: "agent/a",
    title: "Builder",
  });
  assert.equal(
    requests[1].url,
    "http://127.0.0.1:8080/builder/threads?status=active&cursor=next%2Fvalue&limit=20",
  );
  assert.equal(
    requests[2].url,
    "http://127.0.0.1:8080/builder/threads/thread%2Fa/turns?before=older%2Fvalue&limit=50",
  );
  assert.equal(requests[3].url, "http://127.0.0.1:8080/builder/threads/thread%2Fa/messages");
  assert.deepEqual(JSON.parse(requests[3].options.body), {
    content: "build it",
    client_request_id: "request-1",
    ontology_id: "ontology-1",
  });
  assert.equal(requests[3].options.headers["X-Request-ID"], "request-1");
  assert.equal(
    requests[4].url,
    "http://127.0.0.1:8080/builder/threads/thread%2Fa/runs/run%2Fa/resume",
  );
  assert.equal(requests[4].options.headers["X-Request-ID"], "run/a");
  assert.equal(requests[5].options.method, "DELETE");
});

test("Chat API uses durable conversation routes and stable request IDs", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    if (String(url).endsWith("/messages") || String(url).includes("/resume")) {
      return new Response("event: run_completed\ndata: {}\n\n", {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      });
    }
    if (options?.method === "DELETE") return new Response(null, { status: 204 });
    return new Response(JSON.stringify({ chat: {}, chats: [], messages: [] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await api.createChat("agent/a", "Analysis");
    await api.listChats({ status: "active", cursor: "next/value", limit: 20 });
    await api.getChat("chat/a");
    await api.listChatMessages("chat/a", { before: "older/value", limit: 50 });
    await api.sendChatMessage("chat/a", "hello", "request-1", { market: "HK" });
    await api.resumeChatRun("chat/a", "run/a", "approved", { id: "yes" });
    await api.archiveChat("chat/a");
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].url, "http://127.0.0.1:8080/chats");
  assert.deepEqual(JSON.parse(requests[0].options.body), {
    agent_id: "agent/a",
    title: "Analysis",
  });
  assert.equal(
    requests[1].url,
    "http://127.0.0.1:8080/chats?status=active&cursor=next%2Fvalue&limit=20",
  );
  assert.equal(requests[2].url, "http://127.0.0.1:8080/chats/chat%2Fa");
  assert.equal(
    requests[3].url,
    "http://127.0.0.1:8080/chats/chat%2Fa/messages?before=older%2Fvalue&limit=50",
  );
  assert.deepEqual(JSON.parse(requests[4].options.body), {
    content: "hello",
    client_request_id: "request-1",
    variables: { market: "HK" },
  });
  assert.equal(requests[4].options.headers["X-Request-ID"], "request-1");
  assert.equal(
    requests[5].url,
    "http://127.0.0.1:8080/chats/chat%2Fa/runs/run%2Fa/resume",
  );
  assert.equal(requests[5].options.headers["X-Request-ID"], "run/a");
  assert.equal(requests[6].options.method, "DELETE");
});

test("API surfaces stable error envelope messages", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(JSON.stringify({
    error: { code: "not_found", message: "resource not found", request_id: "request-1" },
  }), {
    status: 404,
    headers: { "Content-Type": "application/json" },
  });
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await assert.rejects(() => api.getChat("missing"), /resource not found/);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("run logs use authenticated list and detail routes", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return new Response(JSON.stringify({ runs: [], total: 0 }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await api.listRuns(new URLSearchParams({ status: "failed", page: "1" }));
    await api.getRun("run/a");
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].url, "http://127.0.0.1:8080/logs/runs?status=failed&page=1");
  assert.equal(requests[1].url, "http://127.0.0.1:8080/logs/runs/run%2Fa");
  assert.equal(requests[1].options.headers["X-API-Key"], "test-key");
});

test("ontology and rule requests use the Agent service proxy", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return new Response(JSON.stringify({ ontologies: [], rules: [], capabilities: {} }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  try {
    const api = createAPI("http://127.0.0.1:8080", "main-key");
    await api.listOntologies();
    await api.listRules();
    await api.getOntologyCapabilities("ontobiz-enterprise", { version: "1", applyRules: true });
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].url, "http://127.0.0.1:8080/api/ontologies");
  assert.equal(requests[1].url, "http://127.0.0.1:8080/api/rules");
  assert.equal(requests[2].url, "http://127.0.0.1:8080/api/ontologies/ontobiz-enterprise/capabilities?version=1&apply_rules=true");
  for (const request of requests) assert.equal(request.options.headers["X-API-Key"], "main-key");
});

test("ontology proxy path is not duplicated behind the web API prefix", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return new Response(JSON.stringify({ ontologies: [] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  try {
    const api = createAPI("https://studio.example.com/api", "main-key");
    await api.listOntologies();
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].url, "https://studio.example.com/api/ontologies");
});

test("deployed mode sends cookies instead of API keys", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return new Response(JSON.stringify({ agents: [], rules: [] }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  };
  try {
    const api = createAPI("https://manager.example.com/apps/ontofly", "ignored-key", { deployed: true });
    await api.listAgents();
    await api.listRules();
  } finally {
    globalThis.fetch = originalFetch;
  }

  for (const request of requests) {
    assert.equal(request.options.credentials, "include");
    assert.equal(request.options.headers["X-API-Key"], undefined);
    assert.equal(request.options.headers.Accept, "application/json");
  }
});

test("deployed mode redirects to the Manager login on 401", async () => {
  const redirects = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response("", { status: 401 });
  try {
    const api = createAPI("https://manager.example.com/apps/ontofly", "ignored-key", {
      deployed: true,
      onUnauthorized: () => redirects.push("/"),
    });
    await assert.rejects(() => api.listAgents(), /HTTP 401/);
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.deepEqual(redirects, ["/"]);
});

test("local mode keeps API keys and does not redirect on 401", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(JSON.stringify({ error: "bad key" }), {
    status: 401,
    headers: { "Content-Type": "application/json" },
  });
  try {
    const api = createAPI("http://127.0.0.1:8080", "test-key");
    await assert.rejects(() => api.listAgents(), /bad key/);
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("deployed mode SSE keeps the exact event-stream Accept header", async () => {
  const requests = [];
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async (url, options) => {
    requests.push({ url, options });
    return new Response("data: [DONE]\n\n", { status: 200 });
  };
  try {
    const api = createAPI("https://manager.example.com/apps/ontofly", "ignored-key", { deployed: true });
    await api.streamRun("agent a", "", "hello", "session-a");
  } finally {
    globalThis.fetch = originalFetch;
  }

  assert.equal(requests[0].options.headers.Accept, "text/event-stream");
  assert.equal(requests[0].options.headers["X-API-Key"], undefined);
  assert.equal(requests[0].options.credentials, "include");
});
