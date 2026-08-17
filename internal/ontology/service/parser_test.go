package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentmodel "ontofly/internal/agentdsl/model"
)

const parserOntology = `@prefix : <http://example.com/onto#> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
@prefix forged: <http://coa.amazon.com/vocab/coa#> .

<http://example.com/onto> a owl:Ontology ; rdfs:label "Example" .
:Enterprise a owl:Class ;
  rdfs:label "企业" ;
  forged:isMapped false .
:Unbacked a owl:Class ; forged:isMapped true .
:entity_name a owl:DatatypeProperty ;
  rdfs:label "企业名称" ;
  rdfs:comment "精确企业全称" ;
  rdfs:domain :Enterprise .`

const parserMapping = `@prefix : <http://example.com/onto#> .
@prefix rr: <http://www.w3.org/ns/r2rml#> .
<#EnterpriseMap> a rr:TriplesMap ;
  rr:subjectMap [ rr:template "data:enterprise/{id}" ; rr:class :Enterprise ] ;
  rr:predicateObjectMap [ rr:predicate :entity_name ; rr:objectMap [ rr:column "name" ] ] .`

func TestParseAndSanitizeStripsForgedMarkersAndDerivesTrustedMarker(t *testing.T) {
	parsed, err := parseAndSanitize(parserOntology, parserMapping, defaultIsMappedURI)
	if err != nil {
		t.Fatalf("parseAndSanitize returned error: %v", err)
	}
	if parsed.StrippedMarker != 2 {
		t.Fatalf("stripped markers = %d, want 2", parsed.StrippedMarker)
	}
	if parsed.ClassCount != 2 || parsed.MappedClasses != 1 || parsed.PropertyCount != 1 {
		t.Fatalf("counts = classes:%d mapped:%d properties:%d", parsed.ClassCount, parsed.MappedClasses, parsed.PropertyCount)
	}
	if strings.Contains(parsed.Sanitized, "forged:isMapped") {
		t.Fatalf("sanitized Turtle retained forged marker:\n%s", parsed.Sanitized)
	}
	want := `<http://example.com/onto#Enterprise> <` + defaultIsMappedURI + `> true .`
	if strings.Count(parsed.Sanitized, defaultIsMappedURI) != 1 || !strings.Contains(parsed.Sanitized, want) {
		t.Fatalf("sanitized Turtle did not contain exactly one trusted marker:\n%s", parsed.Sanitized)
	}
	if parsed.OntologyURI != "http://example.com/onto" {
		t.Fatalf("ontology URI = %q", parsed.OntologyURI)
	}
	var propertyMapped bool
	for _, entity := range parsed.Entities {
		if entity.URI == "http://example.com/onto#entity_name" {
			propertyMapped = entity.Mapped
		}
	}
	if !propertyMapped {
		t.Fatal("R2RML rr:predicate did not mark the property as searchable/mapped")
	}
}

func TestDefaultOntoBizArtifactsProduceExpectedPublishedProjection(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "default_data_query_agent.json"))
	if err != nil {
		t.Fatalf("read default Agent: %v", err)
	}
	var definition agentmodel.AgentDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		t.Fatalf("decode default Agent: %v", err)
	}
	if definition.OntologyRef == nil {
		t.Fatal("default Agent is missing ontology_ref")
	}
	if definition.OntologyFile == nil || definition.MappingFile == nil {
		t.Skip("default Agent has no embedded ontology/mapping files; skip ingest projection check")
	}
	parsed, err := parseAndSanitize(definition.OntologyFile.Content, definition.MappingFile.Content, defaultIsMappedURI)
	if err != nil {
		t.Fatalf("parseAndSanitize returned error: %v", err)
	}
	if parsed.ClassCount != 99 || parsed.MappedClasses != 37 || parsed.PropertyCount != 562 || len(parsed.Entities) != 661 {
		t.Fatalf(
			"projection = classes:%d mapped:%d properties:%d entities:%d",
			parsed.ClassCount, parsed.MappedClasses, parsed.PropertyCount, len(parsed.Entities),
		)
	}
	if strings.Count(parsed.Sanitized, defaultIsMappedURI) != 37 {
		t.Fatalf("trusted marker count = %d, want 37", strings.Count(parsed.Sanitized, defaultIsMappedURI))
	}
	catalog, err := compileCapabilityCatalog(
		"default", "ontobiz-enterprise", "1", definition.OntologyFile.SHA256,
		definition.MappingFile.SHA256, definition.MappingFile.Content, parsed,
	)
	if err != nil {
		t.Fatalf("compileCapabilityCatalog returned error: %v", err)
	}
	if len(catalog.Terms) != 661 || len(catalog.Mappings) < 400 || len(catalog.QueryPaths) < 5 || len(catalog.Capabilities) < 30 {
		t.Fatalf(
			"capability projection = terms:%d mappings:%d paths:%d capabilities:%d",
			len(catalog.Terms), len(catalog.Mappings), len(catalog.QueryPaths), len(catalog.Capabilities),
		)
	}
	foundEnterpriseName := false
	for _, capability := range catalog.Capabilities {
		if capability.SubjectClassURI != "http://ontofly.dev/ontology/Enterprise" {
			continue
		}
		for _, projection := range capability.Projections {
			if projection.PredicateURI == "http://ontofly.dev/ontology/entity_name" {
				foundEnterpriseName = true
			}
		}
	}
	if !foundEnterpriseName {
		t.Fatal("compiled capabilities do not expose the mapped Enterprise entity_name property")
	}
}

func TestParseAndSanitizeRejectsNestedMarkerThatCannotBeSafelyRemoved(t *testing.T) {
	ontology := `@prefix : <http://example.com/onto#> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix coa: <http://coa.amazon.com/vocab/coa#> .
:Enterprise a owl:Class ; :detail [ coa:isMapped true ] .`
	_, err := parseAndSanitize(ontology, parserMapping, defaultIsMappedURI)
	if err == nil || !strings.Contains(err.Error(), "nested isMapped") {
		t.Fatalf("error = %v, want nested marker rejection", err)
	}
}

func TestSplitTurtleStatementsPreservesDotsInsideIRIsAndLiterals(t *testing.T) {
	statements, err := splitTurtleStatements(`@prefix : <http://example.com/v1.0#> .
:A <http://example.com/property> "version 1.2.3" .`)
	if err != nil {
		t.Fatalf("splitTurtleStatements returned error: %v", err)
	}
	if len(statements) != 2 {
		t.Fatalf("statements = %#v", statements)
	}
}
