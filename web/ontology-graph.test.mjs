import assert from "node:assert/strict";
import test from "node:test";

import {
  catalogStats,
  catalogToCapabilityGraph,
  catalogToMappingGraph,
  catalogToOntologyGraph,
  classifyPreviewChanges,
  diffCapabilityGraphs,
  localName,
  termLabel,
} from "./ontology-graph.js";
import { pickModeForConfigKey, pickModeForRuleType } from "./rule-config.js";

const NS = "http://example.com/onto#";

const fixtureCatalog = () => ({
  namespace: "default",
  ontology_id: "demo",
  version: "1",
  terms: [
    { uri: `${NS}Company`, kind: "class", label: "公司", mapped: true, super_classes: [`${NS}Org`] },
    { uri: `${NS}Org`, kind: "class", label: "组织", mapped: false },
    { uri: `${NS}Person`, kind: "class", label: "员工", mapped: true },
    {
      uri: `${NS}worksFor`,
      kind: "property",
      label: "任职于",
      domains: [`${NS}Person`],
      ranges: [`${NS}Company`],
      inverse_of: `${NS}employs`,
    },
    {
      uri: `${NS}employs`,
      kind: "property",
      label: "雇佣",
      domains: [`${NS}Company`],
      ranges: [`${NS}Person`],
      inverse_of: `${NS}worksFor`,
    },
    { uri: `${NS}salary`, kind: "property", label: "薪资", domains: [`${NS}Person`], ranges: ["http://www.w3.org/2001/XMLSchema#double"] },
  ],
  mappings: [
    { id: "b1", triples_map_id: "tm_person", table_name: "person", class_uri: `${NS}Person`, predicate_uri: `${NS}salary`, column: "salary" },
    { id: "b2", triples_map_id: "tm_person", table_name: "person", class_uri: `${NS}Person`, predicate_uri: `${NS}worksFor`, column: "company_id", parent_triples_map: "tm_company", join_conditions: [{ child_column: "company_id", parent_column: "id" }] },
    { id: "b3", triples_map_id: "tm_company", table_name: "company", class_uri: `${NS}Company`, predicate_uri: `${NS}employs`, column: "name" },
  ],
  query_paths: [
    {
      id: "path1",
      predicate_uri: `${NS}worksFor`,
      from_class_uri: `${NS}Person`,
      to_class_uri: `${NS}Company`,
      triples_map_id: "tm_person",
      parent_triples_map: "tm_company",
      join_conditions: [{ child_column: "company_id", parent_column: "id" }],
      verified: false,
      direction: "inverse",
    },
  ],
  capabilities: [
    {
      id: "cap_person",
      triples_map_id: "tm_person",
      subject_class_uri: `${NS}Person`,
      table_name: "person",
      projections: [
        { name: "salary", predicate_uri: `${NS}salary`, binding_id: "b1", filterable: true },
        { name: "name", predicate_uri: `${NS}name`, binding_id: "b4", filterable: true },
      ],
      query_path_ids: ["path1"],
      verification: { mapping_valid: true, domain_range_valid: true, issues: [] },
    },
  ],
});

test("localName extracts the fragment after # or /", () => {
  assert.equal(localName(`${NS}Company`), "Company");
  assert.equal(localName("http://x.org/ns/Thing"), "Thing");
  assert.equal(localName("Thing"), "Thing");
  assert.equal(termLabel({ uri: `${NS}Company`, label: "公司" }), "公司");
  assert.equal(termLabel({ uri: `${NS}Company` }), "Company");
});

test("catalogStats counts classes, properties, mappings, and capabilities", () => {
  const stats = catalogStats(fixtureCatalog());
  assert.deepEqual(stats, { classes: 3, properties: 3, mappings: 3, capabilities: 1, paths: 1 });
  assert.deepEqual(catalogStats(null), { classes: 0, properties: 0, mappings: 0, capabilities: 0, paths: 0 });
});

test("catalogToOntologyGraph merges inverse pairs and keeps subclass edges", () => {
  const graph = catalogToOntologyGraph(fixtureCatalog());
  assert.equal(graph.nodes.length, 3);
  const person = graph.nodes.find((node) => node.id === `${NS}Person`);
  assert.equal(person.mapped, true);
  assert.equal(person.degree, 2); // worksFor + salary declare Person as domain

  const propertyLinks = graph.links.filter((link) => link.kind === "property");
  // worksFor x Company is one merged bidirectional edge; salary has a
  // datatype range outside the class set and produces no edge.
  assert.equal(propertyLinks.length, 1);
  assert.equal(propertyLinks[0].bidirectional, true);
  assert.match(propertyLinks[0].label, /⇄/);

  const subclassLinks = graph.links.filter((link) => link.kind === "subclass");
  assert.equal(subclassLinks.length, 1);
  assert.equal(subclassLinks[0].source, `${NS}Company`);
  assert.equal(subclassLinks[0].target, `${NS}Org`);
});

test("catalogToMappingGraph groups tables, classes, links, and joins", () => {
  const graph = catalogToMappingGraph(fixtureCatalog());
  assert.deepEqual(graph.tables.map((table) => table.name), ["company", "person"]);
  const person = graph.tables.find((table) => table.name === "person");
  assert.deepEqual(person.columns.sort(), ["company_id", "salary"]);
  assert.equal(graph.links.length, 3);
  assert.equal(graph.joins.length, 1);
  assert.deepEqual(graph.joins[0], {
    id: "join:person.company_id->company.id",
    childTable: "person",
    childColumn: "company_id",
    parentTable: "company",
    parentColumn: "id",
  });
  const personClass = graph.classes.find((klass) => klass.uri === `${NS}Person`);
  assert.equal(personClass.predicates.length, 2);
});

test("catalogToCapabilityGraph creates stub nodes and marks unverified paths", () => {
  const graph = catalogToCapabilityGraph(fixtureCatalog());
  assert.equal(graph.nodes.length, 2);
  const company = graph.nodes.find((node) => node.id === `${NS}Company`);
  assert.equal(company.capability, null); // path-only endpoint becomes a stub
  const person = graph.nodes.find((node) => node.id === `${NS}Person`);
  assert.equal(person.capability.id, "cap_person");
  assert.equal(graph.links.length, 1);
  assert.equal(graph.links[0].verified, false);
  assert.match(graph.links[0].label, /⇄/); // inverse direction marker
});

test("diffCapabilityGraphs reports hidden/added capabilities, paths, and projections", () => {
  const base = fixtureCatalog();
  const enhanced = fixtureCatalog();
  enhanced.capabilities = [
    {
      ...base.capabilities[0],
      projections: [
        { name: "name", predicate_uri: `${NS}name`, binding_id: "b4", filterable: false, filter_disabled_reason: "rule" },
        { name: "extra", predicate_uri: `${NS}extra`, binding_id: "b9", filterable: true },
      ],
    },
  ];
  enhanced.query_paths = [];
  const diff = diffCapabilityGraphs(base, enhanced);
  assert.deepEqual(diff.hiddenPaths, ["path1"]);
  assert.deepEqual(diff.hiddenProjections, [`cap_person|${NS}salary`]);
  assert.deepEqual(diff.addedProjections, [`cap_person|${NS}extra`]);
  assert.deepEqual(diff.disabledFilters, [`cap_person|${NS}name`]);
  assert.deepEqual(diff.hiddenCapabilities, []);
  assert.deepEqual(diff.addedCapabilities, []);
});

test("diffCapabilityGraphs detects hidden and added capabilities", () => {
  const base = fixtureCatalog();
  const enhanced = fixtureCatalog();
  enhanced.capabilities = [];
  const diff = diffCapabilityGraphs(base, enhanced);
  assert.deepEqual(diff.hiddenCapabilities, [`${NS}Person`]);
  const reverse = diffCapabilityGraphs(enhanced, base);
  assert.deepEqual(reverse.addedCapabilities, [`${NS}Person`]);
});

test("classifyPreviewChanges splits preview items into red and green sets", () => {
  const highlight = classifyPreviewChanges({
    affected_capabilities: [
      { id: "cap1", uri: `${NS}Person`, changes: ["capability hidden"] },
      { id: "cap2", uri: `${NS}Company`, changes: ["projection http://x#p added"] },
    ],
    affected_paths: [{ id: "path1", uri: `${NS}worksFor`, changes: ["path hidden"] }],
  });
  assert.deepEqual(highlight.red.nodes, [`${NS}Person`]);
  assert.deepEqual(highlight.green.nodes, [`${NS}Company`]);
  assert.deepEqual(highlight.red.links, ["path1"]);
  assert.equal(highlight.hasChanges, true);
  assert.equal(classifyPreviewChanges({}).hasChanges, false);
});

test("picker modes map rule types and config keys to selection modes", () => {
  assert.equal(pickModeForRuleType("hide_capability"), "class");
  assert.equal(pickModeForRuleType("hide_projection"), "projection");
  assert.equal(pickModeForRuleType("forbid_filter"), "projection");
  assert.equal(pickModeForRuleType("hide_path"), "path");
  assert.equal(pickModeForRuleType("add_path"), "add_path");
  assert.equal(pickModeForConfigKey("predicate_uri"), "projection");
  assert.equal(pickModeForConfigKey("projection_uri"), "projection");
  assert.equal(pickModeForConfigKey("from_class"), "class");
  assert.equal(pickModeForConfigKey("to_class"), "class");
  assert.equal(pickModeForConfigKey("capability_class"), "class");
  assert.equal(pickModeForConfigKey("column"), null);
});
