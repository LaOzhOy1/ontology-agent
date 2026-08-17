import assert from "node:assert/strict";
import test from "node:test";

import {
  RULE_TYPES,
  buildRulePayload,
  configFieldsForType,
  draftFromRule,
  emptyRuleDraft,
  filterRules,
  ruleTypeIDs,
  sortRules,
  validateRulePayload,
} from "./rule-config.js";

test("every rule type from the spec has a config schema", () => {
  assert.deepEqual(ruleTypeIDs(), [
    "hide_capability",
    "hide_projection",
    "hide_path",
    "forbid_filter",
    "inject_filter",
    "add_projection",
    "add_path",
    "override_constraint",
  ]);
  for (const { id } of RULE_TYPES) {
    assert.ok(Array.isArray(configFieldsForType(id)), `${id} should define config fields`);
  }
});

test("hide types need no config parameters", () => {
  assert.deepEqual(configFieldsForType("hide_capability"), []);
  assert.deepEqual(configFieldsForType("hide_projection"), []);
  assert.deepEqual(configFieldsForType("hide_path"), []);
});

test("config field schemas match the spec table", () => {
  assert.deepEqual(
    configFieldsForType("inject_filter").map((field) => field.key),
    ["projection_uri", "operator", "value"],
  );
  assert.deepEqual(configFieldsForType("inject_filter")[1].options, ["eq", "in", "gt", "lt", "contains"]);
  assert.deepEqual(
    configFieldsForType("add_path").map((field) => field.key),
    ["from_class", "to_class", "predicate_uri", "child_column", "parent_column"],
  );
  assert.deepEqual(configFieldsForType("override_constraint")[1].options, [
    "mapping_valid",
    "domain_range_valid",
    "verified",
  ]);
  const filterable = configFieldsForType("add_projection").find((field) => field.key === "filterable");
  assert.equal(filterable.kind, "bool");
  assert.equal(filterable.default, true);
});

test("buildRulePayload trims input and drops empty optional fields", () => {
  const payload = buildRulePayload({
    ...emptyRuleDraft(),
    name: "  隐藏薪资  ",
    description: " ",
    ontology_id: "",
    target_iris: [" http://example.com/onto#salary ", ""],
  });
  assert.deepEqual(payload, {
    name: "隐藏薪资",
    type: "hide_projection",
    status: "active",
    priority: 0,
    target_iris: ["http://example.com/onto#salary"],
  });
});

test("buildRulePayload coerces bool and any config values", () => {
  const draft = {
    ...emptyRuleDraft(),
    name: "补充企业邮箱",
    type: "add_projection",
    config: {
      capability_class: "http://example.com/onto#Enterprise",
      predicate_uri: "http://example.com/onto#email",
      column: "contact_email",
      datatype: "",
      filterable: "false",
    },
  };
  const payload = buildRulePayload(draft);
  assert.equal(payload.config.filterable, false);
  assert.equal(payload.config.datatype, undefined);

  const injectPayload = buildRulePayload({
    ...emptyRuleDraft(),
    name: "交易必须带日期过滤",
    type: "inject_filter",
    config: { projection_uri: "http://example.com/onto#transactionDate", operator: "gt", value: '"2024-01-01"' },
  });
  assert.equal(injectPayload.config.value, "2024-01-01");
  const numericPayload = buildRulePayload({
    ...emptyRuleDraft(),
    name: "n",
    type: "inject_filter",
    config: { projection_uri: "u", operator: "gt", value: "42" },
  });
  assert.equal(numericPayload.config.value, 42);
});

test("buildRulePayload keeps the id only when editing", () => {
  const fresh = buildRulePayload({ ...emptyRuleDraft(), name: "a" });
  assert.equal("id" in fresh, false);
  const existing = buildRulePayload({ ...emptyRuleDraft(), id: "rule_ab12cd34", name: "a" });
  assert.equal(existing.id, "rule_ab12cd34");
});

test("validateRulePayload reports missing name and required config", () => {
  const errors = validateRulePayload(buildRulePayload({ ...emptyRuleDraft(), type: "forbid_filter" }));
  assert.deepEqual(
    errors.map((error) => error.key),
    ["rules.errorNameRequired", "rules.errorConfigRequired"],
  );
  assert.equal(errors[1].values.field, "reason");
  assert.deepEqual(validateRulePayload(buildRulePayload({ ...emptyRuleDraft(), name: "ok" })), []);
});

test("filterRules matches name, id, and type case-insensitively", () => {
  const rules = [
    { id: "rule_1", name: "隐藏薪资", type: "hide_projection" },
    { id: "rule_2", name: "补充邮箱", type: "add_projection" },
  ];
  assert.equal(filterRules(rules, "").length, 2);
  assert.deepEqual(filterRules(rules, "薪资"), [rules[0]]);
  assert.deepEqual(filterRules(rules, "RULE_2"), [rules[1]]);
  assert.deepEqual(filterRules(rules, "add_"), [rules[1]]);
  assert.deepEqual(filterRules(rules, "不存在"), []);
});

test("sortRules orders by priority desc, then name", () => {
  const rules = [
    { id: "1", name: "b", priority: 10 },
    { id: "2", name: "a", priority: 100 },
    { id: "3", name: "a", priority: 10 },
  ];
  assert.deepEqual(
    sortRules(rules).map((rule) => rule.id),
    ["2", "3", "1"],
  );
  assert.equal(rules[0].id, "1", "sortRules must not mutate the input");
});

test("draftFromRule normalizes missing fields and unknown types", () => {
  const draft = draftFromRule({ id: "rule_1", name: "x", type: "unknown_type", status: "inactive" });
  assert.equal(draft.type, "hide_projection");
  assert.equal(draft.status, "inactive");
  assert.equal(draft.priority, 0);
  assert.deepEqual(draft.target_iris, []);
  assert.deepEqual(draft.config, {});
});
