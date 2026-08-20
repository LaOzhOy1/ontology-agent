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
