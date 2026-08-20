package tool

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ontologymodel "ontofly/internal/ontology/model"
	ontologyquery "ontofly/internal/ontology/query"
	"ontofly/internal/requestidentity"
	rulemodel "ontofly/internal/rule/model"
)

type fakeLoader struct {
	catalog *ontologymodel.CapabilityCatalog
	err     error
}

func (f fakeLoader) GetCapabilities(_ context.Context, _, _, _ string) (*ontologymodel.CapabilityCatalog, error) {
	return f.catalog, f.err
}

type fakeRuleLister struct {
	rules []rulemodel.Rule
}

func (f fakeRuleLister) ListActive(_ context.Context) ([]rulemodel.Rule, error) {
	return f.rules, nil
}

func testCatalog() *ontologymodel.CapabilityCatalog {
	return &ontologymodel.CapabilityCatalog{
		SchemaVersion: "1", CompilerVersion: "test", OntologyID: "enterprise", Version: "1",
		Terms: []ontologymodel.SemanticTerm{
			{URI: "http://ontofly.dev/ontology/Enterprise", Kind: "class", Label: "企业", Comment: "公司工商主体", Mapped: true},
			{URI: "http://ontofly.dev/ontology/Branch", Kind: "class", Label: "分支机构", Mapped: true},
			{URI: "http://ontofly.dev/ontology/entity_name", Kind: "datatype_property", Label: "企业名称", Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Mapped: true},
			{URI: "http://ontofly.dev/ontology/branch_name", Kind: "datatype_property", Label: "分支名称", Domains: []string{"http://ontofly.dev/ontology/Branch"}, Mapped: true},
			{URI: "http://ontofly.dev/ontology/has_branch", Kind: "object_property", Label: "设立分支", Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Ranges: []string{"http://ontofly.dev/ontology/Branch"}, Mapped: true},
			{URI: "http://ontofly.dev/ontology/salary", Kind: "datatype_property", Label: "薪资", Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Mapped: true},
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
				Projections: []ontologymodel.CapabilityProjection{
					{Name: "entity_name", PredicateURI: "http://ontofly.dev/ontology/entity_name", BindingID: "binding:name", Filterable: true},
					{Name: "salary", PredicateURI: "http://ontofly.dev/ontology/salary", BindingID: "binding:salary", Filterable: true},
				},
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

const validEnterpriseQuery = `SELECT ?name WHERE {
  ?e a <http://ontofly.dev/ontology/Enterprise> ;
    <http://ontofly.dev/ontology/entity_name> ?name .
  FILTER(?name = "测试企业")
}`

func TestQueryContextReturnsConstraintsFromHideRule(t *testing.T) {
	hideSalary := rulemodel.Rule{
		ID: "rule_hide_salary", Name: "隐藏薪资", Type: rulemodel.RuleTypeHideProjection,
		Status: rulemodel.RuleStatusActive, Priority: 100,
		TargetIRIs: []string{"http://ontofly.dev/ontology/salary"},
	}
	tool := NewQueryContextTool(Deps{Loader: fakeLoader{catalog: testCatalog()}, Rules: fakeRuleLister{rules: []rulemodel.Rule{hideSalary}}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "mapping_ids": []any{"map:enterprise"}, "question": "企业名称",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload, ok := result.(queryContextResult)
	if !ok {
		t.Fatalf("result type = %T", result)
	}
	if len(payload.Capabilities) != 1 || payload.Capabilities[0].CapabilityID != "capability:enterprise" {
		t.Fatalf("capabilities = %#v", payload.Capabilities)
	}
	for _, projection := range payload.Capabilities[0].Projections {
		if projection.PredicateURI == "http://ontofly.dev/ontology/salary" {
			t.Fatal("hidden salary projection leaked into the query context")
		}
	}
	if len(payload.Constraints.ForbiddenPredicates) != 1 || payload.Constraints.ForbiddenPredicates[0] != "http://ontofly.dev/ontology/salary" {
		t.Fatalf("forbidden_predicates = %#v", payload.Constraints.ForbiddenPredicates)
	}
	if payload.RuleGuidance == "" {
		t.Fatal("rule_guidance is empty")
	}
}

func TestQueryContextFiltersCapabilitiesByMappingIDs(t *testing.T) {
	tool := NewQueryContextTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "mapping_ids": []any{"map:branch"}, "question": "分支名称",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload := result.(queryContextResult)
	if len(payload.Capabilities) != 1 || payload.Capabilities[0].CapabilityID != "capability:branch" {
		t.Fatalf("capabilities = %#v, want only the branch capability", payload.Capabilities)
	}
}

func TestQueryContextRequiresQuestionAndExistingOntology(t *testing.T) {
	tool := NewQueryContextTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	if _, err := tool.Call(context.Background(), map[string]any{"ontology_id": "enterprise", "question": ""}); err == nil {
		t.Fatal("empty question was accepted")
	}
	missing := NewQueryContextTool(Deps{Loader: fakeLoader{err: fmt.Errorf("ontology not found")}})
	if _, err := missing.Call(context.Background(), map[string]any{"ontology_id": "nope", "question": "企业"}); err == nil {
		t.Fatal("unknown ontology was accepted")
	}
}

func TestValidateSPARQLValidAndInvalid(t *testing.T) {
	tool := NewValidateSPARQLTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	valid, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "mapping_ids": []any{}, "sparql": validEnterpriseQuery, "capability_id": "capability:enterprise",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	validPayload := valid.(validateResult)
	if !validPayload.Valid || len(validPayload.Errors) != 0 {
		t.Fatalf("valid payload = %#v", validPayload)
	}
	if len(validPayload.Allowlist.Projections) != 2 || len(validPayload.Allowlist.QueryPaths) != 1 {
		t.Fatalf("allowlist = %#v", validPayload.Allowlist)
	}

	invalid, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "sparql": `SELECT ?s WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://evil.example.com/secret> ?s . FILTER(?s = "x") }`,
		"capability_id": "capability:enterprise",
	})
	if err != nil {
		t.Fatalf("Call returned error for invalid SPARQL: %v", err)
	}
	invalidPayload := invalid.(validateResult)
	if invalidPayload.Valid || len(invalidPayload.Errors) == 0 {
		t.Fatalf("invalid payload = %#v", invalidPayload)
	}
}

func TestValidateSPARQLRejectsRuleHiddenPredicate(t *testing.T) {
	hideSalary := rulemodel.Rule{
		ID: "rule_hide_salary", Name: "隐藏薪资", Type: rulemodel.RuleTypeHideProjection,
		Status: rulemodel.RuleStatusActive, TargetIRIs: []string{"http://ontofly.dev/ontology/salary"},
	}
	tool := NewValidateSPARQLTool(Deps{Loader: fakeLoader{catalog: testCatalog()}, Rules: fakeRuleLister{rules: []rulemodel.Rule{hideSalary}}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "capability_id": "capability:enterprise",
		"sparql": `SELECT ?salary WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://ontofly.dev/ontology/salary> ?salary . FILTER(?salary > 1000) }`,
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload := result.(validateResult)
	if payload.Valid || !strings.Contains(payload.Errors[0], "is restricted by business rule") {
		t.Fatalf("payload = %#v, want business rule rejection", payload)
	}
}

func TestExecuteSPARQLValidatesThenExecutes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/sparql-query" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		if r.Header.Get(requestidentity.HeaderUsername) != "ada" ||
			r.Header.Get(requestidentity.HeaderToken) != "user-token" {
			t.Fatalf("request identity headers = %q / %q",
				r.Header.Get(requestidentity.HeaderUsername), r.Header.Get(requestidentity.HeaderToken))
		}
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_, _ = w.Write([]byte(`{"head":{"vars":["name"]},"results":{"bindings":[{"name":{"type":"literal","value":"测试企业"}}]}}`))
	}))
	defer server.Close()

	ontop := ontologyquery.NewOntopClient(ontologyquery.OntopConfig{BaseURL: server.URL, QueryPath: "/sparql", HTTPClient: server.Client()})
	tool := NewExecuteSPARQLTool(Deps{Loader: fakeLoader{catalog: testCatalog()}, Ontop: ontop})
	ctx := requestidentity.WithContext(context.Background(), requestidentity.Identity{Username: "ada", Token: "user-token"})
	result, err := tool.Call(ctx, map[string]any{
		"ontology_id": "enterprise", "sparql": validEnterpriseQuery, "capability_id": "capability:enterprise",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload := result.(executeResult)
	if payload.RowCount != 1 || payload.Rows[0]["name"] != "测试企业" || !strings.Contains(payload.SPARQL, "SELECT DISTINCT") {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestExecuteSPARQLRejectsMutationAndHiddenPredicatesWithoutCapability(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	hideSalary := rulemodel.Rule{
		ID: "rule_hide_salary", Name: "隐藏薪资", Type: rulemodel.RuleTypeHideProjection,
		Status: rulemodel.RuleStatusActive, TargetIRIs: []string{"http://ontofly.dev/ontology/salary"},
	}
	ontop := ontologyquery.NewOntopClient(ontologyquery.OntopConfig{BaseURL: server.URL, QueryPath: "/sparql", HTTPClient: server.Client()})
	tool := NewExecuteSPARQLTool(Deps{Loader: fakeLoader{catalog: testCatalog()}, Rules: fakeRuleLister{rules: []rulemodel.Rule{hideSalary}}, Ontop: ontop})

	if _, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "sparql": `DELETE WHERE { ?s ?p ?o }`,
	}); err == nil {
		t.Fatal("mutation was accepted")
	}
	if _, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise",
		"sparql":      `SELECT ?salary WHERE { ?e a <http://ontofly.dev/ontology/Enterprise> ; <http://ontofly.dev/ontology/salary> ?salary . FILTER(?salary > 1000) }`,
	}); err == nil || !strings.Contains(err.Error(), "is restricted by business rule") {
		t.Fatalf("hidden predicate error = %v, want business rule rejection", err)
	}
	if called {
		t.Fatal("Ontop was called for a rejected query")
	}
}
