import test from "node:test";
import assert from "node:assert/strict";
import { buildBuilderRunInput } from "./builder-input.js";

test("builder modification input uses the target agent ontology binding", () => {
  assert.deepEqual(
    buildBuilderRunInput(" enable todo ", {
      targetAgentID: "default-agent",
      ontologyBinding: { ontology_id: "enterprise", version: "2" },
    }),
    {
      request: "enable todo",
      ontology_id: "enterprise",
      target_agent_id: "default-agent",
    },
  );
});

test("builder input falls back to the legacy ontology reference", () => {
  assert.equal(
    buildBuilderRunInput("change it", {
      targetAgentID: "legacy-agent",
      ontologyRef: { ontology_id: "legacy-enterprise" },
    }).ontology_id,
    "legacy-enterprise",
  );
});

test("builder creation input leaves target and ontology empty when not selected", () => {
  assert.deepEqual(buildBuilderRunInput("create an agent"), {
    request: "create an agent",
    ontology_id: "",
    target_agent_id: "",
  });
});
