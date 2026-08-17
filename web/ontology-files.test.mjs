import assert from "node:assert/strict";
import test from "node:test";

import { readOntologyFilePair, TTLFileError, validateTTLContent } from "./ontology-files.js";

const ontology = "@prefix owl: <http://www.w3.org/2002/07/owl#> .\n<#Enterprise> a owl:Class .";
const mapping = "@prefix rr: <http://www.w3.org/ns/r2rml#> .\n<#EnterpriseMap> a rr:TriplesMap .";

test("reads an ontology and R2RML mapping as an integrity-tagged pair", async () => {
  const pair = await readOntologyFilePair(file("ontology.ttl", ontology), file("mapping.ttl", mapping));
  assert.equal(pair.ontology.file_name, "ontology.ttl");
  assert.equal(pair.mapping.media_type, "text/turtle");
  assert.equal(pair.ontology.content, ontology);
  assert.match(pair.mapping.sha256, /^[a-f0-9]{64}$/);
});

test("requires both files and rejects a non-R2RML mapping", async () => {
  await assert.rejects(
    () => readOntologyFilePair(file("ontology.ttl", ontology), null),
    (error) => error instanceof TTLFileError && error.code === "mappingRequired",
  );
  assert.throws(
    () => validateTTLContent(ontology, "mapping"),
    (error) => error instanceof TTLFileError && error.code === "mappingR2RMLMissing",
  );
});

function file(name, content) {
  return {
    name,
    size: new TextEncoder().encode(content).byteLength,
    text: async () => content,
  };
}
