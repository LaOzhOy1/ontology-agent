import assert from "node:assert/strict";
import test from "node:test";

import { draftPayload, normalizeNodeConfig, toDslNode } from "./workflow-state.js";

test("typed node configs serialize without a shared flat config", () => {
  const code = {
    id: "code_1",
    type: "code",
    x: 10,
    y: 20,
    config: normalizeNodeConfig({
      type: "code",
      code_config: { language: "javascript", code: "function main() { return ['a']; }", result_variable: "items" },
    }),
  };
  const serialized = toDslNode(code);
  assert.equal(serialized.config, undefined);
  assert.equal(serialized.code_config.result_variable, "items");
});

test("draft edges preserve If/Else source handles", () => {
  const payload = draftPayload({
    agentId: "conditional",
    agentName: "Conditional",
    sessionId: "session",
    failureStrategy: "fail_fast",
    nodes: [
      { id: "start", type: "trigger", x: 0, y: 0, config: {} },
      { id: "end", type: "end", x: 10, y: 0, config: {} },
    ],
    edges: [{ source: "start", target: "end", sourceHandle: "yes" }],
  });
  assert.equal(payload.dsl.edges[0].source_handle, "yes");
});
