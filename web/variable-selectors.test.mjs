import assert from "node:assert/strict";
import test from "node:test";

import {
  formatPlaceholder,
  formatSelector,
  insertPlaceholderAtCursor,
  parseSelector,
  upstreamNodeIDs,
  nodeOutputSuggestions,
  variableSuggestions,
} from "./variable-selectors.js";

test("selector parser preserves a structured path", () => {
  assert.deepEqual(parseSelector("code_1.profile.name"), ["code_1", "profile", "name"]);
  assert.deepEqual(parseSelector('["code_1","tags","0"]'), ["code_1", "tags", "0"]);
  assert.equal(formatSelector(["sys", "input", "items"]), "sys.input.items");
});

test("selector suggestions only expose transitive upstream nodes when edges are provided", () => {
  const edges = [
    { source: "start", target: "code_1" },
    { source: "code_1", target: "route" },
    { source: "route", target: "downstream" },
  ];
  assert.deepEqual([...upstreamNodeIDs(edges, "route")].sort(), ["code_1", "start"]);
  const suggestions = variableSuggestions([
    { id: "start", type: "trigger", config: {} },
    { id: "code_1", type: "code", config: { outputs: { score: { type: "number" } } } },
    { id: "downstream", type: "agent", config: {} },
  ], "route", edges);
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "code_1.score"));
  assert.ok(!suggestions.some((item) => formatSelector(item.selector) === "downstream"));
});

test("suggestions expose typed node outputs", () => {
  const suggestions = variableSuggestions([
    { id: "code_1", type: "code", config: { outputs: { profile: { type: "map" } } } },
    { id: "agent", type: "agent", config: {} },
  ]);
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "code_1.profile" && item.type === "map"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent.text" && item.type === "string"));
});

test("suggestions recursively expose typed map and list paths", () => {
  const suggestions = variableSuggestions([
    {
      id: "code_1",
      type: "code",
      config: {
        outputs: {
          profile: { type: "map", properties: { score: { type: "number" } } },
          tags: { type: "list", items: { type: "string" } },
        },
      },
    },
  ]);
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "code_1.profile.score" && item.type === "number"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "code_1.tags.0" && item.type === "string"));
});

test("suggestions always expose agent text/finish_reason/think defaults", () => {
  const suggestions = variableSuggestions([{ id: "agent_1", type: "agent", config: {} }]);
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.text" && item.type === "string"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.finish_reason" && item.type === "string"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.think" && item.type === "string"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.todos" && item.type === "array"));
  assert.ok(!suggestions.some((item) => formatSelector(item.selector) === "agent_1.structured_output"));
  assert.ok(!suggestions.some((item) => formatSelector(item.selector) === "agent_1"));
});

test("suggestions additively expose nested structured_output fields when enabled", () => {
  const suggestions = variableSuggestions([
    {
      id: "agent_1",
      type: "agent",
      config: {
        structured_output: {
          enabled: true,
          schema: {
            type: "map",
            properties: {
              answer: { type: "string" },
              score: { type: "number" },
              detail: { type: "map", properties: { reason: { type: "string" } } },
            },
          },
        },
      },
    },
  ]);
  // Defaults stay present alongside the additive structured field.
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.text" && item.type === "string"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.structured_output" && item.type === "map"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.structured_output.answer" && item.type === "string"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.structured_output.score" && item.type === "number"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "agent_1.structured_output.detail.reason" && item.type === "string"));
});

test("formatPlaceholder wraps a selector in the backend's {{#...#}} interpolation syntax", () => {
  assert.equal(formatPlaceholder(["sys", "input", "name"]), "{{#sys.input.name#}}");
  assert.equal(formatPlaceholder("agent_1.model_result"), "{{#agent_1.model_result#}}");
});

test("insertPlaceholderAtCursor splices a token at the cursor and reports the new cursor position", () => {
  const result = insertPlaceholderAtCursor("Hello , welcome", 6, 6, ["sys", "input", "name"]);
  assert.equal(result.text, "Hello {{#sys.input.name#}}, welcome");
  assert.equal(result.cursor, 6 + "{{#sys.input.name#}}".length);
});

test("insertPlaceholderAtCursor replaces a selected range instead of inserting at both ends", () => {
  const result = insertPlaceholderAtCursor("Hello OLD text", 6, 9, ["agent_1", "model_result"]);
  assert.equal(result.text, "Hello {{#agent_1.model_result#}} text");
});

test("insertPlaceholderAtCursor clamps out-of-range offsets to the text length", () => {
  const result = insertPlaceholderAtCursor("hi", 50, 50, ["sys", "input"]);
  assert.equal(result.text, "hi{{#sys.input#}}");
  assert.equal(result.cursor, 2 + "{{#sys.input#}}".length);
});

test("variableSuggestions includes declared chat variables under the chat namespace", () => {
  const suggestions = variableSuggestions(
    [{ id: "trigger", type: "trigger" }],
    "code_1",
    [],
    [{ name: "current_symbol", type: "text" }, { name: "market" }, { name: "" }],
  );
  const chat = suggestions.filter((item) => item.selector[0] === "chat");
  assert.equal(chat.length, 2);
  assert.deepEqual(chat[0].selector, ["chat", "current_symbol"]);
  assert.equal(chat[0].type, "text");
  assert.deepEqual(chat[1].selector, ["chat", "market"]);
});

test("nodeOutputSuggestions surfaces implicit outputs per node type", () => {
  assert.deepEqual(nodeOutputSuggestions({ id: "route", type: "if_else", config: {} }).map((o) => o.selector), [
    ["route", "result"],
    ["route", "selected_case_id"],
  ]);
  assert.deepEqual(nodeOutputSuggestions({ id: "merge", type: "variable_aggregator", config: {} }).map((o) => o.selector), [
    ["merge", "output"],
  ]);
  assert.deepEqual(nodeOutputSuggestions({ id: "save", type: "assigner", config: {} }).map((o) => o.selector), [
    ["save", "assigned_count"],
  ]);
  // Agent with no mappings exposes portai-aligned text/finish_reason/think/todos.
  assert.deepEqual(nodeOutputSuggestions({ id: "a", type: "agent", config: {} }).map((o) => o.selector), [
    ["a", "text"],
    ["a", "finish_reason"],
    ["a", "think"],
    ["a", "todos"],
  ]);
  // End node produces nothing referenceable.
  assert.deepEqual(nodeOutputSuggestions({ id: "end", type: "end", config: {} }), []);
});
