import assert from "node:assert/strict";
import test from "node:test";

import { DEMO_MODE_STORAGE_KEY, demoModeEnabled, successfulBackendRun } from "./run-policy.js";

test("demo simulation requires an explicit browser flag", () => {
  const values = new Map();
  const storage = { getItem: (key) => values.get(key) ?? null };
  assert.equal(demoModeEnabled(storage), false);
  values.set(DEMO_MODE_STORAGE_KEY, "false");
  assert.equal(demoModeEnabled(storage), false);
  values.set(DEMO_MODE_STORAGE_KEY, "true");
  assert.equal(demoModeEnabled(storage), true);
});

test("only a completed all-backend run can unlock publish", () => {
  const success = [{ source: "backend-sse", status: "success" }];
  assert.equal(successfulBackendRun(success, true), true);
  assert.equal(successfulBackendRun(success, false), false);
  assert.equal(successfulBackendRun([{ source: "local-simulation", status: "success" }], true), false);
  assert.equal(successfulBackendRun([{ source: "backend-sse", status: "failed" }], true), false);
  assert.equal(successfulBackendRun(success, true, true), false);
});
