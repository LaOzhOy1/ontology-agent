import assert from "node:assert/strict";
import test from "node:test";

import {
  canonicalizeConditionOperator,
  comparisonValueType,
  conditionOperatorNeedsValue,
  defaultOperatorForVariableType,
  nextConditionCaseID,
  operatorsForVariableType,
  parseConditionLiteral,
} from "./if-else-config.js";

test("legacy comparison aliases normalize to the canonical editor operators", () => {
  assert.equal(canonicalizeConditionOperator("greater_than"), ">");
  assert.equal(canonicalizeConditionOperator("not_exists"), "not exists");
  assert.equal(comparisonValueType("map", "contains"), "string");
});

test("If Else operators follow the selected variable type", () => {
  const stringOperators = operatorsForVariableType("string").map((item) => item.value);
  const numberOperators = operatorsForVariableType("number").map((item) => item.value);
  assert.ok(stringOperators.includes("contains"));
  assert.ok(!stringOperators.includes(">"));
  assert.ok(numberOperators.includes(">="));
  assert.ok(!numberOperators.includes("contains"));
  assert.equal(defaultOperatorForVariableType("map"), "not empty");
});

test("If Else literal parsing preserves typed comparison values", () => {
  assert.deepEqual(parseConditionLiteral("42", "number"), { valid: true, value: 42 });
  assert.deepEqual(parseConditionLiteral("false", "boolean"), { valid: true, value: false });
  assert.deepEqual(parseConditionLiteral('["a","b"]', "list"), { valid: true, value: ["a", "b"] });
  assert.equal(parseConditionLiteral("{}", "list").valid, false);
  assert.equal(conditionOperatorNeedsValue("not empty"), false);
  assert.equal(conditionOperatorNeedsValue("is"), true);
});

test("If Else case IDs fill the first available slot", () => {
  assert.equal(nextConditionCaseID([{ id: "case_1" }, { id: "case_3" }]), "case_2");
});
