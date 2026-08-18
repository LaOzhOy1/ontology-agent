import assert from "node:assert/strict";
import test from "node:test";

import {
  ONTOLOGY_MCP_SERVER_ID,
  mappingOptionsFromCatalog,
  normalizeOntologyBinding,
  ontologyOptionsFromRecords,
  syncOntologyMCPServer,
  versionsFromRecords,
} from "./ontology-binding.js";

test("normalizeOntologyBinding keeps only well-formed bindings", () => {
  assert.equal(normalizeOntologyBinding(null), null);
  assert.equal(normalizeOntologyBinding({}), null);
  assert.equal(normalizeOntologyBinding({ ontology_id: "  " }), null);
  assert.deepEqual(normalizeOntologyBinding({ ontology_id: "ontobiz-enterprise" }), {
    ontology_id: "ontobiz-enterprise",
    mapping_ids: [],
  });
  assert.deepEqual(
    normalizeOntologyBinding({ ontology_id: "ontobiz-enterprise", version: "2", mapping_ids: ["map:a", "", 7] }),
    { ontology_id: "ontobiz-enterprise", version: "2", mapping_ids: ["map:a", "7"] },
  );
});

test("syncOntologyMCPServer adds and removes the ontology MCP server id", () => {
  const config = { mcp_server_ids: ["other"] };
  syncOntologyMCPServer(config, { ontology_id: "o1", mapping_ids: [] });
  assert.deepEqual(config.mcp_server_ids, ["other", ONTOLOGY_MCP_SERVER_ID]);
  syncOntologyMCPServer(config, { ontology_id: "o1", mapping_ids: [] });
  assert.deepEqual(config.mcp_server_ids, ["other", ONTOLOGY_MCP_SERVER_ID]);
  syncOntologyMCPServer(config, null);
  assert.deepEqual(config.mcp_server_ids, ["other"]);
  const empty = {};
  syncOntologyMCPServer(empty, { ontology_id: "o1", mapping_ids: [] });
  assert.deepEqual(empty.mcp_server_ids, [ONTOLOGY_MCP_SERVER_ID]);
});

test("ontologyOptionsFromRecords dedupes by ontology id and prefers titles", () => {
  const records = [
    { ontology_id: "ontobiz-enterprise", title: "企业本体", version: "1" },
    { ontology_id: "ontobiz-enterprise", title: "企业本体 v2", version: "2" },
    { ontology_id: "ontobiz-legal", version: "1" },
    { ontology_id: "" },
  ];
  assert.deepEqual(ontologyOptionsFromRecords(records), [
    { id: "ontobiz-enterprise", label: "企业本体" },
    { id: "ontobiz-legal", label: "ontobiz-legal" },
  ]);
  assert.deepEqual(versionsFromRecords(records, "ontobiz-enterprise"), ["1", "2"]);
  assert.deepEqual(versionsFromRecords(records, "missing"), []);
});

test("mappingOptionsFromCatalog lists unique triples map ids", () => {
  const catalog = {
    mappings: [{ id: "binding-1", triples_map_id: "map:enterprise" }, { id: "binding-2", triples_map_id: "map:branch" }],
    capabilities: [
      { id: "cap:1", triples_map_id: "map:enterprise" },
      { id: "cap:2", triples_map_id: "map:finance" },
      { id: "cap:3" },
    ],
  };
  assert.deepEqual(mappingOptionsFromCatalog(catalog), ["map:enterprise", "map:branch", "map:finance"]);
  assert.deepEqual(mappingOptionsFromCatalog(null), []);
  assert.deepEqual(mappingOptionsFromCatalog({}), []);
});
