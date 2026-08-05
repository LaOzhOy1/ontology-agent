import assert from "node:assert/strict";
import test from "node:test";

import { createAutoSaveController } from "./auto-save.js";

test("auto save debounces rapid edits", async () => {
  let saves = 0;
  const controller = createAutoSaveController({
    wait: 10,
    save: async () => {
      saves += 1;
      return { synced: true };
    },
  });
  controller.markDirty();
  controller.markDirty();
  controller.markDirty();
  await delay(30);
  assert.equal(saves, 1);
  assert.equal(controller.isDirty(), false);
  controller.dispose();
});

test("flush serializes writes and saves edits made during a request", async () => {
  const releases = [];
  let active = 0;
  let maxActive = 0;
  let saves = 0;
  const controller = createAutoSaveController({
    wait: 1000,
    save: async () => {
      saves += 1;
      active += 1;
      maxActive = Math.max(maxActive, active);
      await new Promise((resolve) => releases.push(resolve));
      active -= 1;
      return { synced: true };
    },
  });

  controller.markDirty();
  const firstFlush = controller.flush("run");
  await waitFor(() => releases.length === 1);
  controller.markDirty();
  const secondFlush = controller.flush("run");
  releases.shift()();
  await waitFor(() => releases.length === 1);
  releases.shift()();
  await Promise.all([firstFlush, secondFlush]);

  assert.equal(saves, 2);
  assert.equal(maxActive, 1);
  assert.equal(controller.isDirty(), false);
  controller.dispose();
});

test("a failed automatic save remains dirty and can be retried", async () => {
  let saves = 0;
  const controller = createAutoSaveController({
    wait: 1000,
    save: async () => {
      saves += 1;
      return { synced: saves > 1 };
    },
  });
  controller.markDirty();
  const failed = await controller.flush("auto");
  assert.equal(failed.synced, false);
  assert.equal(controller.isDirty(), true);
  const retried = await controller.flush("run");
  assert.equal(retried.synced, true);
  assert.equal(saves, 2);
  controller.dispose();
});

function delay(milliseconds) {
  return new Promise((resolve) => setTimeout(resolve, milliseconds));
}

async function waitFor(predicate, timeout = 250) {
  const deadline = Date.now() + timeout;
  while (!predicate()) {
    if (Date.now() >= deadline) throw new Error("timed out waiting for autosave state");
    await delay(1);
  }
}
