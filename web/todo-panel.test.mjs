import assert from "node:assert/strict";
import test from "node:test";

import { normalizeTodoStatus, todoViewModel } from "./todo-panel.js";

test("todo view model normalizes items and counts by status", () => {
  const viewModel = todoViewModel([
    { title: "查询本体", status: "done" },
    { title: "生成 SPARQL", status: "in_progress" },
    { title: "整理结果", status: "pending" },
  ]);

  assert.equal(viewModel.total, 3);
  assert.equal(viewModel.done, 1);
  assert.equal(viewModel.inProgress, 1);
  assert.equal(viewModel.pending, 1);
  assert.deepEqual(viewModel.items[0], { title: "查询本体", status: "done" });
});

test("todo view model tolerates unknown statuses and malformed input", () => {
  assert.equal(normalizeTodoStatus("DONE"), "done");
  assert.equal(normalizeTodoStatus("in_progress"), "in_progress");
  assert.equal(normalizeTodoStatus("blocked"), "pending");
  assert.equal(normalizeTodoStatus(undefined), "pending");

  const viewModel = todoViewModel([
    { title: "有效", status: "weird" },
    { title: "  ", status: "done" },
    null,
    "not-an-object",
  ]);
  assert.deepEqual(viewModel.items, [{ title: "有效", status: "pending" }]);
  assert.equal(viewModel.total, 1);
  assert.equal(viewModel.done, 0);

  assert.deepEqual(todoViewModel(null), { items: [], total: 0, done: 0, inProgress: 0, pending: 0 });
  assert.deepEqual(todoViewModel("nope").items, []);
});
