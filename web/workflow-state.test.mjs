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
      parameters: { top_p: 0.8 },
      input_mappings: [{ name: "query", source: "variable", selector: ["start", "text"] }],
      structured_output: { enabled: true, schema: { type: "map", properties: { answer: { type: "string" } } } },
      mcp_tool_whitelist: ["search"],
    },
  });
  assert.equal(restored.provider, "deepseek");
  assert.equal(restored.model_id, "deepseek-v4-flash");
  assert.deepEqual(restored.parameters, { top_p: 0.8 });
  assert.deepEqual(restored.input_mappings, [{ name: "query", source: "variable", selector: ["start", "text"] }]);
  assert.deepEqual(restored.structured_output, { enabled: true, schema: { type: "map", properties: { answer: { type: "string" } } } });
  assert.deepEqual(restored.mcp_tool_whitelist, ["search"]);

  const serialized = toDslNode({ id: "agent", type: "agent", x: 10, y: 20, config: restored });
  assert.equal(serialized.agent_config.provider, "deepseek");
  assert.equal(serialized.agent_config.model_id, "deepseek-v4-flash");
  assert.deepEqual(serialized.agent_config.parameters, { top_p: 0.8 });
  assert.deepEqual(serialized.agent_config.input_mappings, [{ name: "query", source: "variable", selector: ["start", "text"] }]);
  assert.deepEqual(serialized.agent_config.structured_output, { enabled: true, schema: { type: "map", properties: { answer: { type: "string" } } } });
  assert.deepEqual(serialized.agent_config.mcp_tool_whitelist, ["search"]);
});

test("a disabled structured_output is normalized but not serialized", () => {
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: { provider: "deepseek", model_id: "deepseek-v4-flash", system_prompt: "", temperature: 0.3 },
  });
  assert.deepEqual(restored.structured_output, { enabled: false, schema: { type: "map", properties: {} } });
  const serialized = toDslNode({ id: "agent", type: "agent", x: 0, y: 0, config: restored });
  assert.equal(serialized.agent_config.structured_output, undefined);
});

test("ontology_binding serializes at the DSL top level and survives normalizeState", () => {
  const payload = draftPayload({
    agentId: "agent-a",
    agentName: "Agent A",
    sessionId: "session-a",
    failureStrategy: "fail_fast",
    ontologyBinding: { ontology_id: "ontobiz-enterprise", version: "1", mapping_ids: ["map:enterprise"] },
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [{ id: "agent", type: "agent", x: 0, y: 0, config: { provider: "deepseek", model_id: "deepseek-v4-flash" } }],
    edges: [],
  });
  assert.deepEqual(payload.dsl.ontology_binding, {
    ontology_id: "ontobiz-enterprise",
    version: "1",
    mapping_ids: ["map:enterprise"],
  });
  assert.equal(payload.dsl.nodes[0].agent_config.ontology_binding, undefined);

  const unbound = draftPayload({
    agentId: "agent-a",
    agentName: "Agent A",
    sessionId: "session-a",
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [],
    edges: [],
  });
  assert.equal(unbound.dsl.ontology_binding, undefined);
});

test("fundary_pipeline is preserved at the DSL top level", () => {
  const payload = draftPayload({
    agentId: "fundary-agent",
    agentName: "Fundary Agent",
    sessionId: "session-a",
    failureStrategy: "fail_fast",
    fundaryPipeline: {
      pipeline_id: " pipeline-a ",
      schema_id: " schema-a ",
    },
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [],
    edges: [],
  });
  assert.deepEqual(payload.dsl.fundary_pipeline, {
    pipeline_id: "pipeline-a",
    schema_id: "schema-a",
  });
});

test("groups serialize at the DSL top level and are omitted when empty", () => {
  const payload = draftPayload({
    agentId: "agent-a",
    agentName: "Agent A",
    sessionId: "session-a",
    failureStrategy: "fail_fast",
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [],
    edges: [],
    groups: [{ id: "g1", name: "准备阶段", x: 10.4, y: 20.6, width: 480, height: 320 }],
  });
  assert.deepEqual(payload.dsl.groups, [{ id: "g1", name: "准备阶段", x: 10, y: 21, width: 480, height: 320 }]);

  const ungrouped = draftPayload({
    agentId: "agent-a",
    agentName: "Agent A",
    sessionId: "session-a",
    viewport: { x: 0, y: 0, zoom: 1 },
    nodes: [],
    edges: [],
  });
  assert.equal(ungrouped.dsl.groups, undefined);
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

test("tool config and semantic bundle serialize as typed DSL", () => {
  const config = normalizeNodeConfig({
    type: "tool",
    tool_config: {
      skill_id: "input_safety",
      tool_name: "check_input_safety",
      inputs: [{ name: "input", source: "variable", selector: ["sys", "input"] }],
      timeout_ms: 15000,
    },
  });
  const serialized = toDslNode({ id: "safety", type: "tool", x: 10, y: 20, config });
  assert.deepEqual(serialized.tool_config, config);

  const payload = draftPayload({
    agentId: "bundle-agent", agentName: "Bundle", sessionId: "session", failureStrategy: "fail_fast",
    semanticBundleRef: { bundle_id: "enterprise-query", version: "1.2.0" },
    viewport: {}, chatVariables: [], nodes: [], edges: [],
  });
  assert.deepEqual(payload.dsl.semantic_bundle_ref, { bundle_id: "enterprise-query", version: "1.2.0" });
});

test("trigger defaults the user message to the #query input variable", () => {
  const config = normalizeNodeConfig({ type: "trigger", config: {} });
  assert.deepEqual(config, { input_variable: "#query", input_type: "string" });
  const serialized = toDslNode({ id: "start", type: "trigger", x: 0, y: 0, config });
  assert.deepEqual(serialized.trigger_config, config);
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

test("drafts persist the ontology and mapping files read during Agent creation", () => {
  const payload = draftPayload({
    agentId: "ontology-agent",
    agentName: "Ontology Agent",
    sessionId: "session",
    ontologyFile: { file_name: "ontology.ttl", content: "ontology", media_type: "text/turtle", sha256: "abc" },
    mappingFile: { file_name: "mapping.ttl", content: "mapping", media_type: "text/turtle", sha256: "def" },
    nodes: [
      { id: "start", type: "trigger", x: 0, y: 0, config: {} },
      { id: "end", type: "end", x: 10, y: 0, config: {} },
    ],
    edges: [{ source: "start", target: "end" }],
  });
  assert.equal(payload.dsl.ontology_file.file_name, "ontology.ttl");
  assert.equal(payload.dsl.ontology_file.content, "ontology");
  assert.equal(payload.dsl.mapping_file.file_name, "mapping.ttl");
  assert.equal(payload.dsl.mapping_file.sha256, "def");
});

test("drafts preserve a published ontology registry reference", () => {
  const payload = draftPayload({
    agentId: "registry-agent",
    agentName: "Registry Agent",
    sessionId: "session",
    ontologyRef: { namespace: "default", ontology_id: "business", version: "2" },
    nodes: [
      { id: "start", type: "trigger", x: 0, y: 0, config: {} },
      { id: "end", type: "end", x: 10, y: 0, config: {} },
    ],
    edges: [{ source: "start", target: "end" }],
  });
  assert.deepEqual(payload.dsl.ontology_ref, {
    namespace: "default",
    ontology_id: "business",
    version: "2",
  });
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

test("agent todo list config survives the normalize/serialize round trip", () => {
  setModelProviders([]);
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: {
      provider: "deepseek",
      model_id: "deepseek-v4-flash",
      enable_todo_list: true,
    },
  });
  assert.equal(restored.enable_todo_list, true);

  const serialized = toDslNode({ id: "agent", type: "agent", x: 0, y: 0, config: restored });
  assert.equal(serialized.agent_config.enable_todo_list, true);

  const roundTripped = normalizeNodeConfig({ type: "agent", agent_config: serialized.agent_config });
  assert.equal(roundTripped.enable_todo_list, true);
});

test("agent nodes no longer carry chat_display", () => {
  setModelProviders([]);
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: {
      provider: "deepseek",
      model_id: "deepseek-v4-flash",
      chat_display: { think: true, todolist: true },
    },
  });
  assert.equal(restored.chat_display, undefined);

  const serialized = toDslNode({ id: "agent", type: "agent", x: 0, y: 0, config: restored });
  assert.equal(serialized.agent_config.chat_display, undefined);
});

test("todo list defaults are normalized but not serialized", () => {
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: { provider: "deepseek", model_id: "deepseek-v4-flash" },
  });
  assert.equal(restored.enable_todo_list, false);

  const serialized = toDslNode({ id: "agent", type: "agent", x: 0, y: 0, config: restored });
  assert.equal(serialized.agent_config.enable_todo_list, undefined);
});

test("end chat_display survives the round trip and serializes only when checked", () => {
  const restored = normalizeNodeConfig({
    type: "end",
    end_config: {
      outputs: [{ name: "answer", selector: ["agent", "text"] }],
      chat_display: { think: true, todolist: false },
    },
  });
  assert.deepEqual(restored.chat_display, { think: true, todolist: false });

  const serialized = toDslNode({ id: "end", type: "end", x: 0, y: 0, config: restored });
  assert.deepEqual(serialized.end_config.chat_display, { think: true, todolist: false });
  assert.deepEqual(serialized.end_config.outputs, [{ name: "answer", selector: ["agent", "text"] }]);

  const roundTripped = normalizeNodeConfig({ type: "end", end_config: serialized.end_config });
  assert.deepEqual(roundTripped.chat_display, { think: true, todolist: false });

  // Unchecked flags are normalized but dropped from the DSL.
  const unchecked = normalizeNodeConfig({ type: "end", end_config: {} });
  assert.deepEqual(unchecked.chat_display, { think: false, todolist: false });
  assert.equal(toDslNode({ id: "end", type: "end", x: 0, y: 0, config: unchecked }).end_config, undefined);

  // chat_display alone (no outputs) still writes end_config.
  const displayOnly = toDslNode({
    id: "end",
    type: "end",
    x: 0,
    y: 0,
    config: { outputs: [], chat_display: { think: false, todolist: true } },
  });
  assert.deepEqual(displayOnly.end_config, { outputs: [], chat_display: { think: false, todolist: true } });
});

test("agent memory_config survives the normalize/serialize round trip when configured", () => {
  setModelProviders([]);
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: {
      provider: "deepseek",
      model_id: "deepseek-v4-flash",
      memory_config: { configured: true, enabled: true, window_size: 10 },
    },
  });
  assert.deepEqual(restored.memory_config, { configured: true, enabled: true, window_size: 10 });

  const serialized = toDslNode({ id: "agent", type: "agent", x: 0, y: 0, config: restored });
  assert.deepEqual(serialized.agent_config.memory_config, { configured: true, enabled: true, window_size: 10 });

  const roundTripped = normalizeNodeConfig({ type: "agent", agent_config: serialized.agent_config });
  assert.deepEqual(roundTripped.memory_config, { configured: true, enabled: true, window_size: 10 });
});

test("memory_config is normalized with defaults but serialized only when configured", () => {
  const restored = normalizeNodeConfig({
    type: "agent",
    agent_config: { provider: "deepseek", model_id: "deepseek-v4-flash" },
  });
  assert.deepEqual(restored.memory_config, { configured: false, enabled: false, window_size: 6 });

  const serialized = toDslNode({ id: "agent", type: "agent", x: 0, y: 0, config: restored });
  assert.equal(serialized.agent_config.memory_config, undefined);

  const disabled = toDslNode({
    id: "agent",
    type: "agent",
    x: 0,
    y: 0,
    config: { ...restored, memory_config: { configured: true, enabled: false, window_size: 8 } },
  });
  assert.deepEqual(disabled.agent_config.memory_config, { configured: true, enabled: false, window_size: 8 });
});
