import assert from "node:assert/strict";
import test from "node:test";

import { formatSelector, parseSelector, upstreamNodeIDs, variableSuggestions } from "./variable-selectors.js";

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
    { id: "loop", type: "for", config: {} },
  ]);
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "code_1.profile" && item.type === "map"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "loop.items" && item.type === "list"));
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
