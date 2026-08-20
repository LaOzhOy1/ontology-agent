package tool

import (
	"context"
	"strings"
	"testing"

	rulemodel "ontofly/internal/rule/model"
)

func TestSearchOntologyCapabilities(t *testing.T) {
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "企业名称", "kind": "capability",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload := result.(searchOntologyResult)
	if len(payload.Capabilities) == 0 || payload.Capabilities[0].CapabilityID != "capability:enterprise" {
		t.Fatalf("capabilities = %#v", payload.Capabilities)
	}
	summary := payload.Capabilities[0]
	if summary.SubjectLabel != "企业" || len(summary.ProjectionNames) != 2 || summary.ProjectionNames[0] != "entity_name" {
		t.Fatalf("summary = %#v", summary)
	}
	if len(summary.Paths) != 1 || summary.Paths[0].PathID != "path:branch" ||
		summary.Paths[0].Predicate != "has_branch" || summary.Paths[0].From != "Enterprise" ||
		summary.Paths[0].To != "Branch" || !summary.Paths[0].Verified {
		t.Fatalf("paths = %#v", summary.Paths)
	}
	// other dimensions are not searched when kind is set
	if len(payload.Terms) != 0 || len(payload.Paths) != 0 {
		t.Fatalf("unexpected terms/paths: %#v", payload)
	}
}

func TestSearchOntologyTerms(t *testing.T) {
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "薪资", "kind": "term",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	terms := result.(searchOntologyResult).Terms
	if len(terms) != 1 || terms[0].URI != "http://ontofly.dev/ontology/salary" ||
		terms[0].Label != "薪资" || terms[0].Kind != "datatype_property" {
		t.Fatalf("terms = %#v", terms)
	}
}

func TestSearchOntologyPaths(t *testing.T) {
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "设立分支", "kind": "path",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	paths := result.(searchOntologyResult).Paths
	if len(paths) != 1 || paths[0].PathID != "path:branch" ||
		paths[0].PredicateURI != "http://ontofly.dev/ontology/has_branch" ||
		paths[0].PredicateLabel != "设立分支" || paths[0].FromClass != "Enterprise" ||
		paths[0].ToClass != "Branch" || !paths[0].Verified {
		t.Fatalf("paths = %#v", paths)
	}
}

func TestSearchOntologyEmptyResult(t *testing.T) {
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "zzzqqq",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload := result.(searchOntologyResult)
	if len(payload.Capabilities) != 0 || len(payload.Terms) != 0 || len(payload.Paths) != 0 {
		t.Fatalf("expected empty result, got %#v", payload)
	}
}

func TestSearchOntologyLimit(t *testing.T) {
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "名称", "kind": "term", "limit": float64(1),
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	terms := result.(searchOntologyResult).Terms
	if len(terms) != 1 {
		t.Fatalf("expected limit truncation to 1 term, got %#v", terms)
	}
}

func TestSearchOntologySkipsUnverifiedPath(t *testing.T) {
	catalog := testCatalog()
	catalog.QueryPaths[0].Verified = false
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: catalog}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "设立分支", "kind": "path",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if paths := result.(searchOntologyResult).Paths; len(paths) != 0 {
		t.Fatalf("expected unverified path hidden, got %#v", paths)
	}
}

func TestSearchOntologyIncludesRuleAllowedPath(t *testing.T) {
	catalog := testCatalog()
	catalog.QueryPaths[0].Verified = false
	allow := rulemodel.Rule{
		ID: "rule_allow_branch", Name: "放行分支路径", Type: rulemodel.RuleTypeAllowPath,
		Status: rulemodel.RuleStatusActive, TargetIDs: []string{"path:branch"},
	}
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: catalog}, Rules: fakeRuleLister{rules: []rulemodel.Rule{allow}}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "设立分支", "kind": "path",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	paths := result.(searchOntologyResult).Paths
	if len(paths) != 1 || paths[0].PathID != "path:branch" || !paths[0].Verified {
		t.Fatalf("expected rule-allowed path surfaced, got %#v", paths)
	}
}

func TestSearchOntologyBadArguments(t *testing.T) {
	tool := NewSearchOntologyTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	if _, err := tool.Call(context.Background(), map[string]any{"ontology_id": "enterprise"}); err == nil {
		t.Fatal("missing keywords was accepted")
	}
	if _, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "keywords": "企业", "kind": "bogus",
	}); err == nil {
		t.Fatal("unknown kind was accepted")
	}
}

func TestGetCapabilityDetail(t *testing.T) {
	tool := NewCapabilityDetailTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "capability_id": "capability:enterprise",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	payload := result.(capabilityDetailResult)
	if payload.CapabilityID != "capability:enterprise" || payload.SubjectLabel != "企业" {
		t.Fatalf("payload = %#v", payload)
	}
	if len(payload.Projections) != 2 || payload.Projections[0].PredicateURI != "http://ontofly.dev/ontology/entity_name" ||
		payload.Projections[0].Name != "entity_name" || !payload.Projections[0].Filterable {
		t.Fatalf("projections = %#v", payload.Projections)
	}
	if len(payload.Paths) != 1 {
		t.Fatalf("paths = %#v", payload.Paths)
	}
	path := payload.Paths[0]
	if path.PathID != "path:branch" || path.PredicateLabel != "设立分支" ||
		path.FromClass != "Enterprise" || path.ToClass != "Branch" || path.ToClassLabel != "分支机构" {
		t.Fatalf("path = %#v", path)
	}
	if len(path.JoinConditions) != 1 || path.JoinConditions[0].ChildColumn != "id" || path.JoinConditions[0].ParentColumn != "enterprise_id" {
		t.Fatalf("join conditions = %#v", path.JoinConditions)
	}
	if payload.RuleGuidance == "" {
		t.Fatal("rule_guidance is empty")
	}
	if !payload.Verification.MappingValid {
		t.Fatalf("verification = %#v", payload.Verification)
	}
}

func TestGetCapabilityDetailSkipsUnverifiedPath(t *testing.T) {
	catalog := testCatalog()
	catalog.QueryPaths[0].Verified = false
	tool := NewCapabilityDetailTool(Deps{Loader: fakeLoader{catalog: catalog}})
	result, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "capability_id": "capability:enterprise",
	})
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if paths := result.(capabilityDetailResult).Paths; len(paths) != 0 {
		t.Fatalf("expected unverified path hidden, got %#v", paths)
	}
}

func TestGetCapabilityDetailUnknownCapability(t *testing.T) {
	tool := NewCapabilityDetailTool(Deps{Loader: fakeLoader{catalog: testCatalog()}})
	if _, err := tool.Call(context.Background(), map[string]any{
		"ontology_id": "enterprise", "capability_id": "capability:missing",
	}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown capability error = %v, want not found", err)
	}
	if _, err := tool.Call(context.Background(), map[string]any{"ontology_id": "enterprise"}); err == nil {
		t.Fatal("missing capability_id was accepted")
	}
}
