package service

import (
	"encoding/json"
	"reflect"
	"testing"

	"ontofly/internal/ontology/model"
)

const capabilityOntology = `@prefix : <http://example.com/onto#> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .

:Enterprise a owl:Class ; rdfs:label "企业" .
:Branch a owl:Class ; rdfs:label "分支机构" .
:entity_name a owl:DatatypeProperty ; rdfs:label "企业名称" ; rdfs:domain :Enterprise ; rdfs:range xsd:string .
:branch_name a owl:DatatypeProperty ; rdfs:label "分支名称" ; rdfs:domain :Branch ; rdfs:range xsd:string .
:has_branch a owl:ObjectProperty ; rdfs:label "设立分支" ; rdfs:domain :Enterprise ; rdfs:range :Branch .`

const capabilityMapping = `@prefix : <http://example.com/onto#> .
@prefix rr: <http://www.w3.org/ns/r2rml#> .

<#EnterpriseMap> a rr:TriplesMap ;
  rr:logicalTable [ rr:tableName "enterprise" ] ;
  rr:subjectMap [ rr:template "data:enterprise/{id}" ; rr:class :Enterprise ] ;
  rr:predicateObjectMap [
    rr:predicate :entity_name ;
    rr:objectMap [ rr:column "name" ; rr:datatype <http://www.w3.org/2001/XMLSchema#string> ]
  ] ;
  rr:predicateObjectMap [
    rr:predicate :has_branch ;
    rr:objectMap [
      rr:parentTriplesMap <#BranchMap> ;
      rr:joinCondition [ rr:child "id" ; rr:parent "enterprise_id" ]
    ]
  ] .

<#BranchMap> a rr:TriplesMap ;
  rr:logicalTable [ rr:tableName "branch" ] ;
  rr:subjectMap [ rr:template "data:branch/{branch_id}" ; rr:class :Branch ] ;
  rr:predicateObjectMap [
    rr:predicate :branch_name ;
    rr:objectMap [ rr:column "branch_name" ; rr:datatype <http://www.w3.org/2001/XMLSchema#string> ]
  ] .`

func TestCompileCapabilityCatalogDerivesBindingsPathsAndCapabilities(t *testing.T) {
	parsed, err := parseAndSanitize(capabilityOntology, capabilityMapping, defaultIsMappedURI)
	if err != nil {
		t.Fatalf("parseAndSanitize returned error: %v", err)
	}
	catalog, err := compileCapabilityCatalog("default", "business", "1", "ontology-hash", "mapping-hash", capabilityMapping, parsed)
	if err != nil {
		t.Fatalf("compileCapabilityCatalog returned error: %v", err)
	}
	if len(catalog.Mappings) != 3 || len(catalog.QueryPaths) != 1 || len(catalog.Capabilities) != 2 {
		t.Fatalf("catalog counts = mappings:%d paths:%d capabilities:%d", len(catalog.Mappings), len(catalog.QueryPaths), len(catalog.Capabilities))
	}
	path := catalog.QueryPaths[0]
	if !path.Verified || path.FromClassURI != "http://example.com/onto#Enterprise" || path.ToClassURI != "http://example.com/onto#Branch" ||
		len(path.JoinConditions) != 1 || path.JoinConditions[0].ChildColumn != "id" || path.JoinConditions[0].ParentColumn != "enterprise_id" {
		t.Fatalf("derived query path = %#v", path)
	}
	enterprise := capabilityForClass(catalog, "http://example.com/onto#Enterprise")
	if enterprise == nil || !enterprise.Verification.MappingValid || !enterprise.Verification.DomainRangeValid {
		t.Fatalf("enterprise capability = %#v", enterprise)
	}
	if len(enterprise.Projections) != 1 || enterprise.Projections[0].Name != "entity_name" || !enterprise.Projections[0].Filterable {
		t.Fatalf("enterprise projections = %#v", enterprise.Projections)
	}
	if len(enterprise.Parameters) != 1 || enterprise.Parameters[0].Name != "id" || len(enterprise.QueryPathIDs) != 1 {
		t.Fatalf("enterprise parameters/paths = %#v / %#v", enterprise.Parameters, enterprise.QueryPathIDs)
	}
}

func TestCompileCapabilityCatalogIsDeterministic(t *testing.T) {
	parsed, err := parseAndSanitize(capabilityOntology, capabilityMapping, defaultIsMappedURI)
	if err != nil {
		t.Fatal(err)
	}
	first, err := compileCapabilityCatalog("default", "business", "1", "o", "m", capabilityMapping, parsed)
	if err != nil {
		t.Fatal(err)
	}
	second, err := compileCapabilityCatalog("default", "business", "1", "o", "m", capabilityMapping, parsed)
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	if !reflect.DeepEqual(firstJSON, secondJSON) {
		t.Fatal("compiler output is not deterministic")
	}
}

func capabilityForClass(catalog *model.CapabilityCatalog, classURI string) *model.QueryCapability {
	for index := range catalog.Capabilities {
		if catalog.Capabilities[index].SubjectClassURI == classURI {
			return &catalog.Capabilities[index]
		}
	}
	return nil
}
