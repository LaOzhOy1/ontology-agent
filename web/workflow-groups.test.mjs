import test from "node:test";
import assert from "node:assert/strict";

import {
  GROUP_DEFAULT_HEIGHT,
  GROUP_DEFAULT_WIDTH,
  GROUP_MIN_HEIGHT,
  GROUP_MIN_WIDTH,
  clampGroupSize,
  groupContainsNode,
  normalizeGroups,
  toDslGroup,
} from "./workflow-groups.js";

test("normalizeGroups returns empty array for non-array input", () => {
  assert.deepEqual(normalizeGroups(null), []);
  assert.deepEqual(normalizeGroups(undefined), []);
  assert.deepEqual(normalizeGroups("groups"), []);
});

test("normalizeGroups drops entries without an id and fills defaults", () => {
  const groups = normalizeGroups([
    { id: "g1" },
    { name: "no id" },
    { id: "  ", name: "blank id" },
    "garbage",
  ]);
  assert.equal(groups.length, 1);
  assert.deepEqual(groups[0], {
    id: "g1",
    name: "",
    x: 0,
    y: 0,
    width: GROUP_DEFAULT_WIDTH,
    height: GROUP_DEFAULT_HEIGHT,
  });
});

test("normalizeGroups clamps to minimum size and trims name", () => {
  const [group] = normalizeGroups([{ id: "g1", name: "  准备阶段  ", x: "10", y: "20", width: 10, height: 10 }]);
  assert.equal(group.name, "准备阶段");
  assert.equal(group.x, 10);
  assert.equal(group.y, 20);
  assert.equal(group.width, GROUP_MIN_WIDTH);
  assert.equal(group.height, GROUP_MIN_HEIGHT);
});

test("toDslGroup rounds coordinates and enforces minimum size", () => {
  const dsl = toDslGroup({ id: "g1", name: " 阶段 ", x: 10.4, y: 20.6, width: 100.5, height: 500.4 });
  assert.deepEqual(dsl, { id: "g1", name: "阶段", x: 10, y: 21, width: GROUP_MIN_WIDTH, height: 500 });
});

test("clampGroupSize falls back to defaults for non-finite input", () => {
  assert.deepEqual(clampGroupSize(Number.NaN, undefined), {
    width: GROUP_DEFAULT_WIDTH,
    height: GROUP_DEFAULT_HEIGHT,
  });
});

test("groupContainsNode uses the node center point", () => {
  const group = { x: 0, y: 0, width: 400, height: 300 };
  const size = { width: 208, height: 92 };
  assert.equal(groupContainsNode(group, { x: 96, y: 104 }, size), true);
  assert.equal(groupContainsNode(group, { x: 400, y: 0 }, size), false);
  assert.equal(groupContainsNode(group, { x: -300, y: 0 }, size), false);
});
