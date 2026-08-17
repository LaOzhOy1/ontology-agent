import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

import { hasMessage } from "./i18n.js";
import { nodeConfigurationIssues, validateWorkflow } from "./workflow-validation.js";

function validState() {
  return {
    failureStrategy: "fail_fast",
    nodes: [
      { id: "start", type: "trigger", config: {} },
      {
        id: "agent",
        type: "agent",
        config: { provider: "anthropic", model_id: "claude", temperature: 0.3, hitl: false },
      },
      { id: "end", type: "end", config: {} },
    ],
    edges: [
      { id: "one", source: "start", target: "agent" },
      { id: "two", source: "agent", target: "end" },
    ],
  };
}

test("a complete linear workflow passes frontend preflight", () => {
  assert.deepEqual(validateWorkflow(validState()).issues, []);
});

test("cycles and disconnected paths are attributed to canvas nodes", () => {
  const state = validState();
  state.edges = [
    { source: "start", target: "agent" },
    { source: "agent", target: "end" },
    { source: "end", target: "agent" },
  ];
  const result = validateWorkflow(state);
  assert.ok(result.issues.some((issue) => issue.code === "graph.endOutgoing" && issue.nodeId === "end"));
  assert.ok(result.issues.some((issue) => issue.code === "graph.cycle" && issue.nodeId === "agent"));
  assert.ok(result.issues.some((issue) => issue.code === "graph.cycle" && issue.nodeId === "end"));
});

test("an If/Else continue branch may form a bounded loop", () => {
  const state = validState();
  state.nodes.splice(2, 0, {
    id: "route",
    type: "if_else",
    config: {
      cases: [{ id: "again", logical_operator: "and", conditions: [{ selector: ["sys", "input"], operator: "not empty" }] }],
      else_case_id: "done",
      loop: { enabled: true, continue_case_id: "again", max_iterations: 3 },
    },
  });
  state.edges = [
    { source: "start", target: "agent" }, { source: "agent", target: "route" },
    { source: "route", target: "agent", sourceHandle: "again" }, { source: "route", target: "end", sourceHandle: "done" },
  ];
  assert.equal(validateWorkflow(state).valid, true);
});

test("unreachable nodes and nodes without an End path are rejected", () => {
  const state = validState();
  state.nodes.push({ id: "orphan", type: "code", config: { language: "javascript", code: "function main() {}" } });
  const codes = validateWorkflow(state).issues.filter((issue) => issue.nodeId === "orphan").map((issue) => issue.code);
  assert.ok(codes.includes("graph.unreachable"));
  assert.ok(codes.includes("graph.cannotReachEnd"));
});

test("If/Else requires valid conditions and one outgoing edge for every branch", () => {
  const state = validState();
  state.nodes[1] = {
    id: "route",
    type: "if_else",
    config: {
      cases: [{ id: "yes", logical_operator: "and", conditions: [] }],
      else_case_id: "else",
    },
  };
  state.edges = [
    { source: "start", target: "route" },
    { source: "route", target: "end", sourceHandle: "yes" },
  ];
  const codes = validateWorkflow(state).issues.map((issue) => issue.code);
  assert.ok(codes.includes("config.ifElse.condition"));
  assert.ok(codes.includes("graph.branchUnconnected"));
});

test("If/Else accepts upstream variable comparisons and unary operators", () => {
  const valid = nodeConfigurationIssues({
    id: "route",
    type: "if_else",
    config: {
      cases: [{
        id: "qualified",
        logical_operator: "and",
        conditions: [
          { selector: ["score", "value"], operator: ">=", value_selector: ["threshold", "value"] },
          { selector: ["score", "tags"], operator: "not empty" },
        ],
      }],
      else_case_id: "else",
    },
  });
  assert.deepEqual(valid, []);

  const invalid = nodeConfigurationIssues({
    id: "route",
    type: "if_else",
    config: {
      cases: [{ id: "qualified", conditions: [{ selector: ["score", "value"], operator: ">=" }] }],
      else_case_id: "else",
    },
  });
  assert.ok(invalid.some((issue) => issue.code === "config.ifElse.condition"));
});

test("Code validation catches syntax, binding, and timeout errors", () => {
  const issues = nodeConfigurationIssues({
    id: "code",
    type: "code",
    config: {
      language: "javascript",
      code: "function main( {",
      timeout_ms: 40000,
      inputs: [{ name: "payload", selector: [] }, { name: "payload", selector: ["start", "input"] }],
      outputs: { result: { type: "unsupported" } },
    },
  });
  const codes = issues.map((issue) => issue.code);
  assert.ok(codes.includes("config.code.syntax"));
  assert.ok(codes.includes("config.code.timeout"));
  assert.ok(codes.includes("config.code.input"));
  assert.ok(codes.includes("config.code.duplicateInput"));
  assert.ok(codes.includes("config.code.outputType"));
});

test("For is no longer a supported node type", () => {
  const issues = nodeConfigurationIssues({
    id: "loop",
    type: "for",
    config: {
      iterator_selector: [],
      output_selector: [],
      parallelism: 0,
      max_iterations: 10001,
      error_mode: "unknown",
      body: { nodes: [{ id: "only", type: "trigger" }], edges: [] },
    },
  });
  const codes = issues.map((issue) => issue.code);
  assert.ok(codes.includes("node.unsupportedType"));
});

test("HITL is rejected when another node can run concurrently", () => {
  const state = validState();
  state.nodes[1].config.hitl = true;
  state.nodes.splice(2, 0, {
    id: "parallel",
    type: "agent",
    config: { provider: "anthropic", model_id: "claude", temperature: 0.3 },
  });
  state.edges = [
    { source: "start", target: "agent" },
    { source: "start", target: "parallel" },
    { source: "agent", target: "end" },
    { source: "parallel", target: "end" },
  ];
  assert.ok(validateWorkflow(state).issues.some((issue) => issue.code === "graph.hitlParallel"));
});

test("HITL is allowed on a mutually exclusive If/Else branch", () => {
  const state = validState();
  state.nodes.splice(2, 0, {
    id: "route",
    type: "if_else",
    config: {
      cases: [{ id: "safe", logical_operator: "and", conditions: [{ selector: ["sys", "input"], operator: "is", value: "safe" }] }],
      else_case_id: "danger",
    },
  });
  state.nodes[1].config.hitl = true;
  state.nodes.splice(3, 0, {
    id: "danger",
    type: "agent",
    config: { provider: "anthropic", model_id: "claude", temperature: 0.3 },
  });
  state.edges = [
    { source: "start", target: "route" },
    { source: "route", target: "agent", sourceHandle: "safe" },
    { source: "route", target: "danger", sourceHandle: "danger" },
    { source: "agent", target: "end" },
    { source: "danger", target: "end" },
  ];
  assert.ok(!validateWorkflow(state).issues.some((issue) => issue.code === "graph.hitlParallel"));
});

test("Agent selection is checked against the configured provider catalog", () => {
  const state = validState();
  const modelProviders = [{
    id: "anthropic",
    label: "Claude",
    configured: false,
    models: [{ id: "claude", parameters: { temperature: { supported: true, min: 0, max: 1 } } }],
  }];
  state.nodes[1].config.temperature = 1.5;
  const codes = validateWorkflow(state, { modelProviders }).issues.map((issue) => issue.code);
  assert.ok(codes.includes("config.agent.credentials"));
  assert.ok(codes.includes("config.agent.temperatureRange"));
});

test("every dynamically generated validation issue has Chinese and English copy", () => {
  const source = readFileSync(new URL("./workflow-validation.js", import.meta.url), "utf8");
  const codes = [...source.matchAll(/addIssue\(issues, "([^"]+)"/g)].map((match) => match[1]);
  for (const code of new Set(codes)) {
    assert.equal(hasMessage("zh-CN", `validation.${code}`), true, `missing zh-CN validation.${code}`);
    assert.equal(hasMessage("en-US", `validation.${code}`), true, `missing en-US validation.${code}`);
  }
});

test("assigner writing an undeclared chat variable is rejected", () => {
  const state = validState();
  state.chatVariables = [{ name: "current_symbol", type: "text" }];
  state.nodes.splice(2, 0, {
    id: "remember",
    type: "assigner",
    config: { assignments: [{ variable: "unknown_var", selector: ["sys", "input"] }] },
  });
  state.edges = [
    { source: "start", target: "agent" },
    { source: "agent", target: "remember" },
    { source: "remember", target: "end" },
  ];
  const result = validateWorkflow(state);
  assert.ok(result.issues.some((issue) => issue.code === "config.assigner.undeclared" && issue.nodeId === "remember"));
});

test("assigner writing a declared chat variable passes", () => {
  const state = validState();
  state.chatVariables = [{ name: "current_symbol", type: "text" }];
  state.nodes.splice(2, 0, {
    id: "remember",
    type: "assigner",
    config: { assignments: [{ variable: "current_symbol", selector: ["sys", "input"] }] },
  });
  state.edges = [
    { source: "start", target: "agent" },
    { source: "agent", target: "remember" },
    { source: "remember", target: "end" },
  ];
  assert.deepEqual(validateWorkflow(state).issues, []);
});

test("parameter_extractor requires model, instruction, and valid parameters", () => {
  const state = validState();
  state.nodes.splice(2, 0, {
    id: "extract",
    type: "parameter_extractor",
    config: { provider: "", model_id: "", instruction: "", parameters: [] },
  });
  state.edges = [
    { source: "start", target: "agent" },
    { source: "agent", target: "extract" },
    { source: "extract", target: "end" },
  ];
  const result = validateWorkflow(state);
  const codes = result.issues.map((i) => i.code);
  assert.ok(codes.includes("config.paramExtr.model"));
  assert.ok(codes.includes("config.paramExtr.instruction"));
  assert.ok(codes.includes("config.paramExtr.empty"));
});

test("a valid parameter_extractor passes preflight", () => {
  const state = validState();
  state.nodes.splice(2, 0, {
    id: "extract",
    type: "parameter_extractor",
    config: {
      provider: "anthropic",
      model_id: "claude",
      instruction: "Extract the stock symbol.",
      query_selector: ["sys", "input"],
      parameters: [{ name: "symbol", type: "string", required: true, description: "" }],
    },
  });
  state.edges = [
    { source: "start", target: "agent" },
    { source: "agent", target: "extract" },
    { source: "extract", target: "end" },
  ];
  assert.deepEqual(validateWorkflow(state).issues, []);
});

test("a valid tool node passes preflight and invalid selection fails", () => {
  const state = validState();
  const tool = {
    id: "safety",
    type: "tool",
    config: {
      skill_id: "input_safety",
      tool_name: "check_input_safety",
      inputs: [{ name: "input", source: "variable", selector: ["sys", "input"] }],
      timeout_ms: 30000,
    },
  };
  state.nodes.splice(1, 0, tool);
  state.edges = [
    { source: "start", target: "safety" },
    { source: "safety", target: "agent" },
    { source: "agent", target: "end" },
  ];
  assert.deepEqual(validateWorkflow(state).issues, []);
  tool.config.tool_name = "";
  assert.ok(validateWorkflow(state).issues.some((issue) => issue.code === "config.tool.selection"));
});
