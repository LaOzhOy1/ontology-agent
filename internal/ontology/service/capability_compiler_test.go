package service

import (
	"encoding/json"
	"fmt"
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

func TestClassIsOrExtendsTransitivityAndCycleDetection(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		"Company":      {URI: "Company", SuperClasses: []string{"Organization"}},
		"Organization": {URI: "Organization", SuperClasses: []string{"LegalEntity"}},
		"LegalEntity":  {URI: "LegalEntity"},
	}
	if !classIsOrExtends("Company", "LegalEntity", terms, map[string]bool{}) {
		t.Error("expected Company to extend LegalEntity transitively")
	}
	if classIsOrExtends("LegalEntity", "Company", terms, map[string]bool{}) {
		t.Error("expected LegalEntity not to extend Company")
	}
	cyclic := map[string]model.SemanticTerm{
		"A": {URI: "A", SuperClasses: []string{"B"}},
		"B": {URI: "B", SuperClasses: []string{"C"}},
		"C": {URI: "C", SuperClasses: []string{"A"}},
	}
	if classIsOrExtends("A", "External", cyclic, map[string]bool{}) {
		t.Error("expected false for unreachable target in cyclic hierarchy")
	}
}

func TestClassIsOrExtendsHandlesUnknownTerm(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		"Known": {URI: "Known", SuperClasses: []string{"Root"}},
		"Root":  {URI: "Root"},
	}
	if classIsOrExtends("Unknown", "Root", terms, map[string]bool{}) {
		t.Error("expected false when starting from an unknown term")
	}
}

func TestPropertyIsOrExtendsTransitivity(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":hasChild":      {URI: ":hasChild", SuperProperties: []string{":hasDescendant"}},
		":hasDescendant": {URI: ":hasDescendant", SuperProperties: []string{":hasRelative"}},
		":hasRelative":   {URI: ":hasRelative"},
	}
	if !propertyIsOrExtends(":hasChild", ":hasRelative", terms, map[string]bool{}) {
		t.Error("expected :hasChild to extend :hasRelative transitively")
	}
}

func TestPropertyIsOrExtendsCycleDetection(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":propA": {URI: ":propA", SuperProperties: []string{":propB"}},
		":propB": {URI: ":propB", SuperProperties: []string{":propC"}},
		":propC": {URI: ":propC", SuperProperties: []string{":propA"}},
	}
	if propertyIsOrExtends(":propA", ":external", terms, map[string]bool{}) {
		t.Error("expected false for unreachable target in cyclic property hierarchy")
	}
}

func TestPropertyIsOrExtendsNegative(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":propA": {URI: ":propA", SuperProperties: []string{":propB"}},
		":propB": {URI: ":propB"},
		":propC": {URI: ":propC"},
	}
	if propertyIsOrExtends(":propA", ":propC", terms, map[string]bool{}) {
		t.Error("expected propA not to extend propC")
	}
}

func TestPropertyMatchesEmptyExpected(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":anyProp": {URI: ":anyProp"},
	}
	if !propertyMatchesAnyExpected(":anyProp", []string{}, terms) {
		t.Error("expected true for empty expected list")
	}
}

func TestEffectiveDomainsAndRangesInheritSuperProperty(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":hasRelative": {
			URI: ":hasRelative", Domains: []string{":Person"}, Ranges: []string{":Agent"},
		},
		":hasDescendant": {
			URI: ":hasDescendant", SuperProperties: []string{":hasRelative"},
		},
		":hasChild": {
			URI: ":hasChild", SuperProperties: []string{":hasDescendant"},
		},
	}
	domains := effectiveDomains(":hasChild", terms)
	if len(domains) != 1 || domains[0] != ":Person" {
		t.Fatalf("effective domains = %v", domains)
	}
	ranges := effectiveRanges(":hasChild", terms)
	if len(ranges) != 1 || ranges[0] != ":Agent" {
		t.Fatalf("effective ranges = %v", ranges)
	}
}

func TestExpandEquivalentsNormalizesEquivalentClass(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		"Company":    {URI: "Company", EquivalentClasses: []string{"Enterprise"}},
		"Enterprise": {URI: "Enterprise"},
	}
	expanded := expandEquivalents(terms)
	company := expanded["Company"]
	enterprise := expanded["Enterprise"]
	if !contains(company.SuperClasses, "Enterprise") || !contains(enterprise.SuperClasses, "Company") {
		t.Fatalf("bidirectional subClassOf not created: company=%v enterprise=%v", company.SuperClasses, enterprise.SuperClasses)
	}
	if !classIsOrExtends("Company", "Enterprise", expanded, map[string]bool{}) || !classIsOrExtends("Enterprise", "Company", expanded, map[string]bool{}) {
		t.Error("expected equivalent classes to be mutually reachable after expansion")
	}
}

func TestExpandEquivalentsNormalizesEquivalentProperty(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":name":    {URI: ":name", EquivalentProperties: []string{":legalName"}},
		":legalName": {URI: ":legalName"},
	}
	expanded := expandEquivalents(terms)
	name := expanded[":name"]
	legal := expanded[":legalName"]
	if !contains(name.SuperProperties, ":legalName") || !contains(legal.SuperProperties, ":name") {
		t.Fatalf("bidirectional subPropertyOf not created: name=%v legal=%v", name.SuperProperties, legal.SuperProperties)
	}
}

func TestInversePredicatesFindsDeclaredAndReverseDeclarations(t *testing.T) {
	terms := map[string]model.SemanticTerm{
		":hasChild":  {URI: ":hasChild", InverseOf: ":hasParent"},
		":hasParent": {URI: ":hasParent"},
		":owns":      {URI: ":owns"},
		":ownedBy":   {URI: ":ownedBy", InverseOf: ":owns"},
	}
	childInverses := inversePredicates(":hasChild", terms)
	if len(childInverses) != 1 || childInverses[0] != ":hasParent" {
		t.Fatalf("hasChild inverses = %v", childInverses)
	}
	ownsInverses := inversePredicates(":owns", terms)
	if len(ownsInverses) != 1 || ownsInverses[0] != ":ownedBy" {
		t.Fatalf("owns inverses = %v", ownsInverses)
	}
}

const hierarchyOntology = `@prefix : <http://example.com/onto#> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .

:Organization a owl:Class ; rdfs:label "组织" .
:Company a owl:Class ; rdfs:label "公司" ; rdfs:subClassOf :Organization .
:Employee a owl:Class ; rdfs:label "员工" .

:worksFor a owl:ObjectProperty ; rdfs:label "供职于" ; rdfs:domain :Employee ; rdfs:range :Organization .
:employs a owl:ObjectProperty ; rdfs:label "雇用" ; rdfs:domain :Organization ; rdfs:range :Employee ; owl:inverseOf :worksFor .

:personName a owl:DatatypeProperty ; rdfs:label "姓名" ; rdfs:domain :Employee ; rdfs:range xsd:string .
:legalName a owl:DatatypeProperty ; rdfs:label "法定名称" ; rdfs:domain :Organization ; rdfs:range xsd:string .
:tradingName a owl:DatatypeProperty ; rdfs:label "商号" ; rdfs:domain :Company ; rdfs:range xsd:string .

:organizationName a owl:DatatypeProperty ; rdfs:label "组织名称" ; rdfs:domain :Organization ; rdfs:range xsd:string ; owl:equivalentProperty :legalName .
:companyName a owl:DatatypeProperty ; rdfs:label "公司名称" ; rdfs:domain :Company ; rdfs:range xsd:string ; rdfs:subPropertyOf :organizationName .`

const hierarchyMapping = `@prefix : <http://example.com/onto#> .
@prefix rr: <http://www.w3.org/ns/r2rml#> .

<#EmployeeMap> a rr:TriplesMap ;
  rr:logicalTable [ rr:tableName "employee" ] ;
  rr:subjectMap [ rr:template "data:employee/{id}" ; rr:class :Employee ] ;
  rr:predicateObjectMap [
    rr:predicate :personName ;
    rr:objectMap [ rr:column "name" ; rr:datatype <http://www.w3.org/2001/XMLSchema#string> ]
  ] ;
  rr:predicateObjectMap [
    rr:predicate :worksFor ;
    rr:objectMap [
      rr:parentTriplesMap <#CompanyMap> ;
      rr:joinCondition [ rr:child "company_id" ; rr:parent "id" ]
    ]
  ] .

<#CompanyMap> a rr:TriplesMap ;
  rr:logicalTable [ rr:tableName "company" ] ;
  rr:subjectMap [ rr:template "data:company/{id}" ; rr:class :Company ] ;
  rr:predicateObjectMap [
    rr:predicate :tradingName ;
    rr:objectMap [ rr:column "trading_name" ; rr:datatype <http://www.w3.org/2001/XMLSchema#string> ]
  ] ;
  rr:predicateObjectMap [
    rr:predicate :legalName ;
    rr:objectMap [ rr:column "legal_name" ; rr:datatype <http://www.w3.org/2001/XMLSchema#string> ]
  ] ;
  rr:predicateObjectMap [
    rr:predicate :companyName ;
    rr:objectMap [ rr:column "company_name" ; rr:datatype <http://www.w3.org/2001/XMLSchema#string> ]
  ] .`

func TestCapabilityCompilerWithPropertyAndClassHierarchy(t *testing.T) {
	parsed, err := parseAndSanitize(hierarchyOntology, hierarchyMapping, defaultIsMappedURI)
	if err != nil {
		t.Fatalf("parseAndSanitize returned error: %v", err)
	}
	catalog, err := compileCapabilityCatalog("default", "hierarchy", "1", "o", "m", hierarchyMapping, parsed)
	if err != nil {
		t.Fatalf("compileCapabilityCatalog returned error: %v", err)
	}
	if len(catalog.Capabilities) != 2 {
		t.Fatalf("expected 2 capabilities, got %d", len(catalog.Capabilities))
	}
	employee := capabilityForClass(catalog, "http://example.com/onto#Employee")
	company := capabilityForClass(catalog, "http://example.com/onto#Company")
	if employee == nil || company == nil {
		t.Fatalf("missing capability: employee=%v company=%v", employee, company)
	}
	if !employee.Verification.MappingValid || !employee.Verification.DomainRangeValid {
		t.Fatalf("employee capability not verified: %#v", employee.Verification)
	}
	// companyName is a sub-property of organizationName which is equivalent to legalName.
	// Because expandEquivalents normalizes equivalence, companyName inherits the
	// organizationName/legalName domain (Organization). Company satisfies its own
	// domain and the inherited Organization domain through rdfs:subClassOf.
	if len(company.Projections) != 3 {
		t.Fatalf("expected 3 projections on Company, got %d: %#v", len(company.Projections), company.Projections)
	}
	// worksFor has inverse employs, so the compiler should derive an inverse path
	// from Company back to Employee.
	foundInverse := false
	for _, path := range catalog.QueryPaths {
		if path.PredicateURI == "http://example.com/onto#employs" && path.Direction == "inverse" && path.Verified {
			foundInverse = true
			if path.FromClassURI != "http://example.com/onto#Company" || path.ToClassURI != "http://example.com/onto#Employee" {
				t.Fatalf("inverse path direction incorrect: %#v", path)
			}
			if len(path.JoinConditions) != 1 || path.JoinConditions[0].ChildColumn != "id" || path.JoinConditions[0].ParentColumn != "company_id" {
				t.Fatalf("inverse join conditions not swapped: %#v", path.JoinConditions)
			}
		}
	}
	if !foundInverse {
		t.Fatal("expected a verified inverse path for :employs")
	}
	// The inverse path should be reachable from the Company capability.
	if len(company.QueryPathIDs) == 0 {
		t.Fatal("expected Company capability to expose inverse query paths")
	}
}

func TestCapabilityCompilerRejectsIncompatibleInverse(t *testing.T) {
	ontology := `@prefix : <http://example.com/onto#> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
:Company a owl:Class .
:Employee a owl:Class .
:Branch a owl:Class .
:worksFor a owl:ObjectProperty ; rdfs:domain :Employee ; rdfs:range :Company ; owl:inverseOf :employs .
:employs a owl:ObjectProperty ; rdfs:domain :Branch ; rdfs:range :Employee .`
	mapping := `@prefix : <http://example.com/onto#> .
@prefix rr: <http://www.w3.org/ns/r2rml#> .
<#EmployeeMap> a rr:TriplesMap ;
  rr:logicalTable [ rr:tableName "employee" ] ;
  rr:subjectMap [ rr:template "data:employee/{id}" ; rr:class :Employee ] ;
  rr:predicateObjectMap [
    rr:predicate :worksFor ;
    rr:objectMap [ rr:parentTriplesMap <#CompanyMap> ; rr:joinCondition [ rr:child "company_id" ; rr:parent "id" ] ]
  ] .
<#CompanyMap> a rr:TriplesMap ;
  rr:logicalTable [ rr:tableName "company" ] ;
  rr:subjectMap [ rr:template "data:company/{id}" ; rr:class :Company ] .`
	parsed, err := parseAndSanitize(ontology, mapping, defaultIsMappedURI)
	if err != nil {
		t.Fatalf("parseAndSanitize returned error: %v", err)
	}
	catalog, err := compileCapabilityCatalog("default", "bad-inverse", "1", "o", "m", mapping, parsed)
	if err != nil {
		t.Fatalf("compileCapabilityCatalog returned error: %v", err)
	}
	invalidInverse := false
	for _, path := range catalog.QueryPaths {
		if path.PredicateURI == "http://example.com/onto#employs" && path.Direction == "inverse" {
			invalidInverse = true
			if path.Verified || len(path.Issues) == 0 {
				t.Fatalf("expected inverse path to be unverified, got %#v", path)
			}
		}
	}
	if !invalidInverse {
		t.Fatal("expected an unverified inverse path")
	}
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func BenchmarkClassIsOrExtends(b *testing.B) {
	terms := make(map[string]model.SemanticTerm)
	for i := 0; i < 10; i++ {
		uri := fmt.Sprintf(":Class%d", i)
		var superClasses []string
		if i > 0 {
			superClasses = []string{fmt.Sprintf(":Class%d", i-1)}
		}
		terms[uri] = model.SemanticTerm{URI: uri, SuperClasses: superClasses}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		classIsOrExtends(":Class9", ":Class0", terms, map[string]bool{})
	}
}

func BenchmarkPropertyIsOrExtends(b *testing.B) {
	terms := make(map[string]model.SemanticTerm)
	for i := 0; i < 10; i++ {
		uri := fmt.Sprintf(":Prop%d", i)
		var superProperties []string
		if i > 0 {
			superProperties = []string{fmt.Sprintf(":Prop%d", i-1)}
		}
		terms[uri] = model.SemanticTerm{URI: uri, SuperProperties: superProperties}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		propertyIsOrExtends(":Prop9", ":Prop0", terms, map[string]bool{})
	}
}
