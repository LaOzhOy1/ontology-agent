import assert from "node:assert/strict";
import test from "node:test";

import { modelSelectionNeedsReconciliation, setModelProviders } from "./model-providers.js";
import { draftPayload, normalizeNodeConfig, toDslNode } from "./workflow-state.js";
import { nodeConfigurationIssues } from "./workflow-validation.js";

test("restoring a draft preserves its provider before the catalog loads", () => {
  setModelProviders([]);
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: {
      provider: "deepseek",
      model_id: "deepseek-v4-flash",
      system_prompt: "",
      temperature: 0.3,
    },
  });
  assert.equal(restored.provider, "deepseek");
  assert.equal(restored.model_id, "deepseek-v4-flash");

  const serialized = toDslNode({ id: "agent", type: "agent", x: 10, y: 20, config: restored });
  assert.equal(serialized.agent_config.provider, "deepseek");
  assert.equal(serialized.agent_config.model_id, "deepseek-v4-flash");
});

test("a removed provider recovers to the configured DeepSeek provider", () => {
  setModelProviders([
    { id: "deepseek", configured: true, default_model: "deepseek-v4-flash", models: [{ id: "deepseek-v4-flash" }] },
  ]);
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: { provider: "anthropic", model_id: "claude-test", system_prompt: "", temperature: 0.3 },
  });
  assert.equal(restored.provider, "deepseek");
  assert.equal(restored.model_id, "deepseek-v4-flash");
  assert.equal(modelSelectionNeedsReconciliation({ provider: "anthropic", model_id: "claude-test" }), true);
  assert.equal(modelSelectionNeedsReconciliation({ provider: "deepseek", model_id: "deepseek-v4-flash" }), false);
});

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
    viewport: { x: -125, y: 48, zoom: 1.25 },
    nodes: [
      { id: "start", type: "trigger", x: 0, y: 0, config: {} },
      { id: "end", type: "end", x: 10, y: 0, config: {} },
    ],
    edges: [{ source: "start", target: "end", sourceHandle: "yes" }],
  });
  assert.equal(payload.dsl.edges[0].source_handle, "yes");
  assert.deepEqual(payload.dsl.viewport, { x: -125, y: 48, zoom: 1.25 });
  assert.deepEqual(payload.dsl.nodes[1].position, { x: 10, y: 0 });
});

test("If/Else normalization keeps a variable comparison selector", () => {
  const config = normalizeNodeConfig({
    type: "if_else",
    if_else_config: {
      cases: [{
        id: "qualified",
        conditions: [{
          selector: ["score", "value"],
          operator: ">=",
          value_selector: ["threshold", "value"],
        }],
      }],
      else_case_id: "else",
    },
  });
  assert.deepEqual(config.cases[0].conditions[0].value_selector, ["threshold", "value"]);
  assert.equal(Object.prototype.hasOwnProperty.call(config.cases[0].conditions[0], "value"), false);
});

test("If/Else normalization does not manufacture an undefined literal", () => {
  const config = normalizeNodeConfig({
    type: "if_else",
    if_else_config: {
      cases: [{ id: "qualified", conditions: [{ selector: ["score"], operator: "greater_than" }] }],
      else_case_id: "else",
    },
  });
  assert.equal(Object.prototype.hasOwnProperty.call(config.cases[0].conditions[0], "value"), false);
  assert.ok(nodeConfigurationIssues({ id: "route", type: "if_else", config }).some((issue) => issue.code === "config.ifElse.condition"));
});
