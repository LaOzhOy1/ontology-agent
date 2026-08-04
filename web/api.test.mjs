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
