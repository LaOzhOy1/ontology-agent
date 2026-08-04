import assert from "node:assert/strict";
import test from "node:test";

import { formatSelector, parseSelector, variableSuggestions } from "./variable-selectors.js";

test("selector parser preserves a structured path", () => {
  assert.deepEqual(parseSelector("code_1.profile.name"), ["code_1", "profile", "name"]);
  assert.deepEqual(parseSelector('["code_1","tags","0"]'), ["code_1", "tags", "0"]);
  assert.equal(formatSelector(["sys", "input", "items"]), "sys.input.items");
});

test("suggestions expose typed node outputs", () => {
  const suggestions = variableSuggestions([
    { id: "code_1", type: "code", config: { outputs: { profile: { type: "map" } } } },
    { id: "loop", type: "for", config: {} },
  ]);
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "code_1.profile" && item.type === "map"));
  assert.ok(suggestions.some((item) => formatSelector(item.selector) === "loop.items" && item.type === "list"));
});
