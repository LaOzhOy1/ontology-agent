package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ontologymodel "ontofly/internal/ontology/model"
	ruleengine "ontofly/internal/rule/engine"
	rulemodel "ontofly/internal/rule/model"
	"ontofly/internal/skill/dto"
)

func TestCompiledSemanticContextReturnsCapabilitiesInsteadOfWeakTermMatches(t *testing.T) {
	runtime := dto.RuntimeContext{Capabilities: compiledTestCatalog()}
	result, err := (SemanticContextHandler{}).Execute(
		context.Background(), map[string]any{"query": "企业名称", "limit": 10}, runtime,
	)
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !strings.Contains(result.Content, `"mode":"compiled_capabilities"`) ||
		!strings.Contains(result.Content, `"capability_id":"capability:enterprise"`) ||
		!strings.Contains(result.Content, `"verified_query_paths_only"`) ||
		strings.Contains(result.Content, `"matches"`) {
		t.Fatalf("compiled semantic context = %s", result.Content)
	}
}

func TestCompiledCapabilityValidationEnforcesProjectionsAndVerifiedPaths(t *testing.T) {
	runtime := dto.RuntimeContext{Capabilities: compiledTestCatalog()}
	validDirect := `SELECT ?name WHERE {
  ?enterprise a <http://ontofly.dev/ontology/Enterprise> ;
    <http://ontofly.dev/ontology/entity_name> ?name .
  FILTER(STR(?name) = "测试企业")
}`
	if _, err := validateOntologyQueryForCapability(validDirect, "capability:enterprise", runtime); err != nil {
		t.Fatalf("valid direct capability query was rejected: %v", err)
	}
	validPath := `SELECT ?name WHERE {
  ?enterprise a <http://ontofly.dev/ontology/Enterprise> ;
    <http://ontofly.dev/ontology/entity_name> "测试企业" ;
    <http://ontofly.dev/ontology/has_branch> ?branch .
  ?branch a <http://ontofly.dev/ontology/Branch> ;
    <http://ontofly.dev/ontology/branch_name> ?name .
}`
	if _, err := validateOntologyQueryForCapability(validPath, "capability:enterprise", runtime); err != nil {
		t.Fatalf("valid path query was rejected: %v", err)
	}
	invalidQueries := []struct {
		name         string
		capabilityID string
		query        string
		want         string
	}{
		{name: "missing capability", query: validDirect, want: "capability_id is required"},
		{name: "metadata label", capabilityID: "capability:enterprise", query: `SELECT ?name WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://www.w3.org/2000/01/rdf-schema#label> ?name . FILTER(?name = "测试企业") }`, want: "rdfs:label"},
		{name: "foreign predicate", capabilityID: "capability:enterprise", query: `SELECT ?status WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://ontofly.dev/ontology/implement_status> ?status . FILTER(?status = "已执行") }`, want: "not an allowed projection"},
		{name: "target projection without path", capabilityID: "capability:enterprise", query: `SELECT ?name WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> . ?b a <http://ontofly.dev/ontology/Branch> ; <http://ontofly.dev/ontology/branch_name> ?name . FILTER(?name = "分公司") }`, want: "requires a verified query path"},
	}
	for _, test := range invalidQueries {
		t.Run(test.name, func(t *testing.T) {
			_, err := validateOntologyQueryForCapability(test.query, test.capabilityID, runtime)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func compiledTestCatalog() *ontologymodel.CapabilityCatalog {
	return &ontologymodel.CapabilityCatalog{
		SchemaVersion: "1", CompilerVersion: "test", OntologyID: "enterprise", Version: "1",
		Terms: []ontologymodel.SemanticTerm{
			{URI: "http://ontofly.dev/ontology/Enterprise", Kind: "class", Label: "企业", Comment: "公司工商主体", Mapped: true},
			{URI: "http://ontofly.dev/ontology/Branch", Kind: "class", Label: "分支机构", Mapped: true},
			{URI: "http://ontofly.dev/ontology/entity_name", Kind: "datatype_property", Label: "企业名称", Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Mapped: true},
			{URI: "http://ontofly.dev/ontology/branch_name", Kind: "datatype_property", Label: "分支名称", Domains: []string{"http://ontofly.dev/ontology/Branch"}, Mapped: true},
			{URI: "http://ontofly.dev/ontology/has_branch", Kind: "object_property", Label: "设立分支", Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Ranges: []string{"http://ontofly.dev/ontology/Branch"}, Mapped: true},
			{URI: "http://ontofly.dev/ontology/implement_status", Kind: "datatype_property", Label: "执行情况", Domains: []string{"http://ontofly.dev/ontology/EnvironmentPunish"}, Mapped: true},
		},
		QueryPaths: []ontologymodel.QueryPath{{
			ID: "path:branch", PredicateURI: "http://ontofly.dev/ontology/has_branch",
			FromClassURI: "http://ontofly.dev/ontology/Enterprise", ToClassURI: "http://ontofly.dev/ontology/Branch",
			TriplesMapID: "map:enterprise", ParentTriplesMap: "map:branch",
			JoinConditions: []ontologymodel.JoinCondition{{ChildColumn: "id", ParentColumn: "enterprise_id"}}, Verified: true,
		}},
		Capabilities: []ontologymodel.QueryCapability{
			{
				ID: "capability:enterprise", TriplesMapID: "map:enterprise", SubjectClassURI: "http://ontofly.dev/ontology/Enterprise",
				Projections:  []ontologymodel.CapabilityProjection{{Name: "entity_name", PredicateURI: "http://ontofly.dev/ontology/entity_name", BindingID: "binding:name", Filterable: true}},
				QueryPathIDs: []string{"path:branch"}, Verification: ontologymodel.CapabilityVerification{MappingValid: true, DomainRangeValid: true, DataStatus: "not_verified"},
			},
			{
				ID: "capability:branch", TriplesMapID: "map:branch", SubjectClassURI: "http://ontofly.dev/ontology/Branch",
				Projections:  []ontologymodel.CapabilityProjection{{Name: "branch_name", PredicateURI: "http://ontofly.dev/ontology/branch_name", BindingID: "binding:branch-name", Filterable: true}},
				Verification: ontologymodel.CapabilityVerification{MappingValid: true, DomainRangeValid: true, DataStatus: "not_verified"},
			},
		},
	}
}

func TestValidateOntologyQueryRejectsMutationAndUnfilteredScan(t *testing.T) {
	runtime := dto.RuntimeContext{Capabilities: compiledTestCatalog()}
	for _, query := range []string{
		"DELETE WHERE { ?s ?p ?o }",
		"SELECT ?s WHERE { ?s a <http://ontofly.dev/ontology/Enterprise> }",
		`SELECT ?s WHERE { ?s a <http://ontofly.dev/ontology/Unknown> . FILTER(?s = "x") }`,
	} {
		if _, err := validateOntologyQueryForCapability(query, "capability:enterprise", runtime); err == nil {
			t.Fatalf("validateOntologyQuery(%q) accepted unsafe query", query)
		}
	}
}

func TestValidateOntologyQueryAllowsBoundPrefixBaseButRejectsUnknownTerms(t *testing.T) {
	runtime := dto.RuntimeContext{Capabilities: compiledTestCatalog()}
	query := `PREFIX onto: <http://ontofly.dev/ontology/>
SELECT ?name WHERE { ?e a onto:Enterprise ; onto:entity_name ?name . FILTER(?name = "测试企业") }`
	if _, err := validateOntologyQueryForCapability(query, "capability:enterprise", runtime); err != nil {
		t.Fatalf("bound prefix base was rejected: %v", err)
	}
	unknown := `SELECT ?name WHERE { ?e <http://ontofly.dev/ontology/unknown> ?name . FILTER(?name = "测试企业") }`
	if _, err := validateOntologyQueryForCapability(unknown, "capability:enterprise", runtime); err == nil {
		t.Fatal("unknown term below a bound prefix base was accepted")
	}
}

// compiledTestCatalogWithSalary extends compiledTestCatalog with a salary
// projection on the enterprise capability, used to exercise the rule-engine
// defense-in-depth checks.
func compiledTestCatalogWithSalary() *ontologymodel.CapabilityCatalog {
	catalog := compiledTestCatalog()
	catalog.Terms = append(catalog.Terms, ontologymodel.SemanticTerm{
		URI: "http://ontofly.dev/ontology/salary", Kind: "datatype_property", Label: "薪资",
		Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Mapped: true,
	})
	catalog.Capabilities[0].Projections = append(catalog.Capabilities[0].Projections, ontologymodel.CapabilityProjection{
		Name: "salary", PredicateURI: "http://ontofly.dev/ontology/salary", BindingID: "binding:salary", Filterable: true,
	})
	return catalog
}

func TestValidateCompiledCapabilityQueryRejectsRuleHiddenPredicates(t *testing.T) {
	salaryQuery := `SELECT ?salary WHERE {
  ?e a <http://ontofly.dev/ontology/Enterprise> ;
    <http://ontofly.dev/ontology/salary> ?salary .
  FILTER(?salary > 1000)
}`
	hideRule := rulemodel.Rule{
		ID: "rule_hide_salary", Name: "隐藏薪资", Type: rulemodel.RuleTypeHideProjection,
		Status: rulemodel.RuleStatusActive, Priority: 100,
		TargetIRIs: []string{"http://ontofly.dev/ontology/salary"},
	}

	// Sanity: without any rule the salary projection is queryable.
	if _, err := validateOntologyQueryForCapability(salaryQuery, "capability:enterprise", dto.RuntimeContext{Capabilities: compiledTestCatalogWithSalary()}); err != nil {
		t.Fatalf("salary query without rules was rejected: %v", err)
	}

	// hide_projection applied through the engine: the salary query is
	// rejected by the AppliedRules blacklist.
	enhanced := ruleengine.ApplyRules(compiledTestCatalogWithSalary(), []rulemodel.Rule{hideRule})
	if _, err := validateOntologyQueryForCapability(salaryQuery, "capability:enterprise", dto.RuntimeContext{Capabilities: enhanced}); err == nil ||
		!strings.Contains(err.Error(), "is restricted by business rule") {
		t.Fatalf("hidden salary query error = %v, want business rule rejection", err)
	}

	// A hand-written SPARQL that uses the hidden URI without going through
	// inspect_ontology is rejected the same way.
	handWritten := `PREFIX onto: <http://ontofly.dev/ontology/>
SELECT ?salary WHERE { ?e a onto:Enterprise ; onto:salary ?salary . FILTER(?salary > 1000) }`
	if _, err := validateOntologyQueryForCapability(handWritten, "capability:enterprise", dto.RuntimeContext{Capabilities: enhanced}); err == nil ||
		!strings.Contains(err.Error(), "is restricted by business rule") {
		t.Fatalf("hand-written hidden salary query error = %v, want business rule rejection", err)
	}

	// Even when an engine bug leaves the projection in place, the blacklist
	// recorded in AppliedRules still blocks the hidden URI.
	buggy := compiledTestCatalogWithSalary()
	buggy.AppliedRules = []ontologymodel.AppliedRuleEntry{{
		RuleID: hideRule.ID, RuleName: hideRule.Name, Type: string(hideRule.Type),
		Affected: []string{"http://ontofly.dev/ontology/salary"},
	}}
	if _, err := validateOntologyQueryForCapability(salaryQuery, "capability:enterprise", dto.RuntimeContext{Capabilities: buggy}); err == nil ||
		!strings.Contains(err.Error(), "is restricted by business rule") {
		t.Fatalf("buggy engine salary query error = %v, want business rule rejection", err)
	}
}

func TestValidateCompiledCapabilityQueryRejectsPredicatesOutsideCapability(t *testing.T) {
	runtime := dto.RuntimeContext{Capabilities: compiledTestCatalog()}
	query := `SELECT ?secret WHERE {
  ?e a <http://ontofly.dev/ontology/Enterprise> ;
    <http://evil.example.com/secret> ?secret .
  FILTER(?secret = "abc")
}`
	if _, err := validateOntologyQueryForCapability(query, "capability:enterprise", runtime); err == nil ||
		!strings.Contains(err.Error(), "is not permitted by capability") {
		t.Fatalf("foreign predicate error = %v, want allowlist rejection", err)
	}
}

func TestQueryOntologyExecutesGuardedSelect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/sparql-query" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_, _ = w.Write([]byte(`{"head":{"vars":["name"]},"results":{"bindings":[{"name":{"type":"literal","value":"测试企业"}}]}}`))
	}))
	defer server.Close()

	service := NewOntologyQuery(OntologyToolConfig{OntopBaseURL: server.URL, OntopQueryPath: "/sparql", HTTPClient: server.Client()})
	response, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"ontology_query"}, Name: "query_ontology",
		Arguments: map[string]any{
			"purpose":       "企业基本信息",
			"capability_id": "capability:enterprise",
			"sparql":        `SELECT ?name WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://ontofly.dev/ontology/entity_name> ?name . FILTER(?name = "测试企业") }`,
		},
		Runtime: dto.RuntimeContext{Capabilities: compiledTestCatalog()},
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if !strings.Contains(response.Content, `"row_count":1`) || !strings.Contains(response.Content, "SELECT DISTINCT") {
		t.Fatalf("content = %s", response.Content)
	}
}

func TestStrictSemanticSkillsReturnBundleContextAndValidateWithoutExecuting(t *testing.T) {
	service := NewStrictOntologySkills(OntologyToolConfig{})
	runtime := dto.RuntimeContext{
		SemanticBundleID: "enterprise-query", SemanticBundleVersion: "1.2.0",
		Capabilities:     compiledTestCatalog(),
	}
	contextResult, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"semantic_context"}, Name: "get_semantic_context",
		Arguments: map[string]any{"query": "企业名称"}, Runtime: runtime,
	})
	if err != nil {
		t.Fatalf("get_semantic_context returned error: %v", err)
	}
	if !strings.Contains(contextResult.Content, `"bundle_id":"enterprise-query"`) || !strings.Contains(contextResult.Content, `"compiled_capability_required"`) {
		t.Fatalf("semantic context = %s", contextResult.Content)
	}

	validation, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"semantic_query"}, Name: "validate_semantic_query",
		Arguments: map[string]any{
			"purpose":       "企业名称",
			"capability_id": "capability:enterprise",
			"sparql":        `SELECT ?name WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://ontofly.dev/ontology/entity_name> ?name . FILTER(?name = "测试企业") }`,
		}, Runtime: runtime,
	})
	if err != nil {
		t.Fatalf("validate_semantic_query returned error: %v", err)
	}
	if !strings.Contains(validation.Content, `"valid":true`) || !strings.Contains(validation.Content, "SELECT DISTINCT") {
		t.Fatalf("validation = %s", validation.Content)
	}
}

func TestResolveEntitySuggestsSimilarCandidatesWhenExactSearchIsEmpty(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("entity_name")
		requests = append(requests, query)
		w.Header().Set("Content-Type", "application/json")
		if query == "华为" {
			_, _ = fmt.Fprint(w, `{"code":200,"data":{"total":3,"rows":[{"entity_name":"华为技术有限公司海口分公司","entity_id":"huawei-haikou"},{"entity_name":"华为技术有限公司","entity_id":"huawei-tech"},{"entity_name":"华为投资控股有限公司","entity_id":"huawei-hold"}]}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"code":200,"data":{"total":0,"rows":[]}}`)
	}))
	defer server.Close()

	handler := ResolveEntityHandler{
		config: OntologyToolConfig{
			EntityMatchBaseURL: server.URL,
			EntityMatchPath:    "/match",
			EntityMatchAPIKey:  "secret",
		},
		client: server.Client(),
	}
	result, err := handler.Execute(context.Background(), map[string]any{"entity_name": "华为信息技术有限公司"}, dto.RuntimeContext{})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !result.NeedsHuman {
		t.Fatal("expected HITL for similar candidates")
	}
	if len(requests) != 2 || requests[0] != "华为信息技术有限公司" || requests[1] != "华为" {
		t.Fatalf("requests = %#v, want exact then similar query", requests)
	}
	if !strings.Contains(result.HumanPrompt, "相似候选") {
		t.Fatalf("human prompt = %q, want similar candidate copy", result.HumanPrompt)
	}
	if len(result.HumanOptions) != 4 ||
		result.HumanOptions[0].Label != "华为技术有限公司" ||
		result.HumanOptions[1].Label != "华为投资控股有限公司" ||
		result.HumanOptions[2].Label != "华为技术有限公司海口分公司" {
		t.Fatalf("human options = %#v", result.HumanOptions)
	}
	if strings.Contains(result.Content, "entity_id") {
		t.Fatalf("entity_id leaked through disambiguation content: %s", result.Content)
	}
	for _, option := range result.HumanOptions[:3] {
		if value, ok := option.Value.(map[string]any); ok {
			if _, exposed := value["entity_id"]; exposed {
				t.Fatalf("entity_id leaked through HITL option: %#v", option.Value)
			}
		}
	}
}
