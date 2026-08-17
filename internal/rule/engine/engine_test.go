package engine

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	ontologymodel "ontofly/internal/ontology/model"
	"ontofly/internal/rule/model"
)

const (
	testNS          = "http://example.com/onto#"
	classEnterprise = testNS + "Enterprise"
	classEmployee   = testNS + "Employee"
	predName        = testNS + "name"
	predSalary      = testNS + "salary"
	predWorksFor    = testNS + "worksFor"
	predEmail       = testNS + "email"
	existingPathID  = "path:existing"
	enterpriseCapID = "capability:enterprise"
	employeeCapID   = "capability:employee"
)

// testCatalog builds a small catalog fixture with two capabilities, one
// existing path, and a salary projection on both capabilities.
func testCatalog() *ontologymodel.CapabilityCatalog {
	return &ontologymodel.CapabilityCatalog{
		Namespace:  "default",
		OntologyID: "onto-1",
		QueryPaths: []ontologymodel.QueryPath{
			{
				ID:           existingPathID,
				PredicateURI: predWorksFor,
				FromClassURI: classEmployee,
				ToClassURI:   classEnterprise,
				Verified:     true,
			},
		},
		Capabilities: []ontologymodel.QueryCapability{
			{
				ID:              enterpriseCapID,
				SubjectClassURI: classEnterprise,
				Projections: []ontologymodel.CapabilityProjection{
					{Name: "name", PredicateURI: predName, BindingID: "binding:n1", Filterable: true},
					{Name: "salary", PredicateURI: predSalary, BindingID: "binding:s1", Filterable: true},
				},
			},
			{
				ID:              employeeCapID,
				SubjectClassURI: classEmployee,
				Projections: []ontologymodel.CapabilityProjection{
					{Name: "name", PredicateURI: predName, BindingID: "binding:n2", Filterable: true},
					{Name: "salary", PredicateURI: predSalary, BindingID: "binding:s2", Filterable: true},
				},
				QueryPathIDs: []string{existingPathID},
			},
		},
	}
}

func activeRule(ruleType model.RuleType, priority int, targetIRIs []string, config map[string]any) model.Rule {
	return model.Rule{
		ID:         "rule_test" + string(ruleType),
		Name:       "test " + string(ruleType),
		Type:       ruleType,
		Status:     model.RuleStatusActive,
		Priority:   priority,
		TargetIRIs: targetIRIs,
		Config:     config,
	}
}

func projectionPredicates(capability ontologymodel.QueryCapability) []string {
	predicates := []string{}
	for _, projection := range capability.Projections {
		predicates = append(predicates, projection.PredicateURI)
	}
	return predicates
}

func findCapability(catalog *ontologymodel.CapabilityCatalog, id string) *ontologymodel.QueryCapability {
	for index := range catalog.Capabilities {
		if catalog.Capabilities[index].ID == id {
			return &catalog.Capabilities[index]
		}
	}
	return nil
}

func TestApplyRulesEmptyRulesReturnsCopy(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, nil)
	if enhanced == catalog {
		t.Fatal("expected a copy, got the same catalog pointer")
	}
	if !reflect.DeepEqual(catalog, enhanced) {
		t.Fatal("expected enhanced catalog to deep-equal the original")
	}
	if len(enhanced.AppliedRules) != 0 {
		t.Fatalf("expected no applied rules, got %v", enhanced.AppliedRules)
	}
}

func TestApplyRulesIgnoresInactiveAndForeignOntology(t *testing.T) {
	catalog := testCatalog()
	rules := []model.Rule{
		{ID: "r1", Name: "inactive", Type: model.RuleTypeHideProjection, Status: model.RuleStatusInactive, TargetIRIs: []string{predSalary}},
		{ID: "r2", Name: "other ontology", Type: model.RuleTypeHideProjection, Status: model.RuleStatusActive, OntologyID: "onto-2", TargetIRIs: []string{predSalary}},
	}
	enhanced := ApplyRules(catalog, rules)
	if !reflect.DeepEqual(catalog, enhanced) {
		t.Fatal("expected no changes from inactive or foreign-ontology rules")
	}
}

func TestHideCapability(t *testing.T) {
	enhanced := ApplyRules(testCatalog(), []model.Rule{
		activeRule(model.RuleTypeHideCapability, 10, []string{classEnterprise}, nil),
	})
	if len(enhanced.Capabilities) != 1 || enhanced.Capabilities[0].SubjectClassURI != classEmployee {
		t.Fatalf("expected only the employee capability, got %+v", enhanced.Capabilities)
	}
	if got := enhanced.AppliedRules[0].Affected; !reflect.DeepEqual(got, []string{classEnterprise}) {
		t.Fatalf("expected affected [%s], got %v", classEnterprise, got)
	}
}

func TestHideCapabilityByTargetID(t *testing.T) {
	rule := activeRule(model.RuleTypeHideCapability, 10, nil, nil)
	rule.TargetIDs = []string{employeeCapID}
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	if len(enhanced.Capabilities) != 1 || enhanced.Capabilities[0].ID != enterpriseCapID {
		t.Fatalf("expected only the enterprise capability, got %+v", enhanced.Capabilities)
	}
}

func TestHideCapabilityNoTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeHideCapability, 10, []string{testNS + "Missing"}, nil),
	})
	if len(enhanced.Capabilities) != 2 {
		t.Fatalf("expected 2 capabilities, got %d", len(enhanced.Capabilities))
	}
	if got := enhanced.AppliedRules[0].Affected; len(got) != 0 {
		t.Fatalf("expected empty affected, got %v", got)
	}
}

func TestHideProjection(t *testing.T) {
	enhanced := ApplyRules(testCatalog(), []model.Rule{
		activeRule(model.RuleTypeHideProjection, 10, []string{predSalary}, nil),
	})
	for _, capability := range enhanced.Capabilities {
		if predicates := projectionPredicates(capability); !reflect.DeepEqual(predicates, []string{predName}) {
			t.Fatalf("expected salary removed from %s, got %v", capability.ID, predicates)
		}
	}
	if got := enhanced.AppliedRules[0].Affected; !reflect.DeepEqual(got, []string{predSalary}) {
		t.Fatalf("expected affected [%s], got %v", predSalary, got)
	}
}

func TestHideProjectionNoTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeHideProjection, 10, []string{testNS + "missing"}, nil),
	})
	for _, capability := range enhanced.Capabilities {
		if len(capability.Projections) != 2 {
			t.Fatalf("expected 2 projections in %s, got %d", capability.ID, len(capability.Projections))
		}
	}
}

func TestHidePath(t *testing.T) {
	enhanced := ApplyRules(testCatalog(), []model.Rule{
		activeRule(model.RuleTypeHidePath, 10, []string{predWorksFor}, nil),
	})
	if len(enhanced.QueryPaths) != 0 {
		t.Fatalf("expected no query paths, got %+v", enhanced.QueryPaths)
	}
	if got := findCapability(enhanced, employeeCapID).QueryPathIDs; len(got) != 0 {
		t.Fatalf("expected path ID removed from capability, got %v", got)
	}
	if got := enhanced.AppliedRules[0].Affected; !reflect.DeepEqual(got, []string{predWorksFor}) {
		t.Fatalf("expected affected [%s], got %v", predWorksFor, got)
	}
}

func TestHidePathNoTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeHidePath, 10, []string{testNS + "missing"}, nil),
	})
	if len(enhanced.QueryPaths) != 1 {
		t.Fatalf("expected 1 query path, got %d", len(enhanced.QueryPaths))
	}
	if got := findCapability(enhanced, employeeCapID).QueryPathIDs; !reflect.DeepEqual(got, []string{existingPathID}) {
		t.Fatalf("expected path IDs unchanged, got %v", got)
	}
}

func TestForbidFilter(t *testing.T) {
	rule := activeRule(model.RuleTypeForbidFilter, 10, []string{predName}, map[string]any{"reason": "PII"})
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	for _, capability := range enhanced.Capabilities {
		projection := capability.Projections[0]
		if projection.Filterable {
			t.Fatalf("expected name filter disabled in %s", capability.ID)
		}
		if projection.FilterDisabledReason != "PII" {
			t.Fatalf("expected reason PII, got %q", projection.FilterDisabledReason)
		}
		// salary projection untouched
		if !capability.Projections[1].Filterable {
			t.Fatalf("expected salary filter unchanged in %s", capability.ID)
		}
	}
}

func TestForbidFilterNoTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeForbidFilter, 10, []string{testNS + "missing"}, map[string]any{"reason": "x"}),
	})
	for _, capability := range enhanced.Capabilities {
		for _, projection := range capability.Projections {
			if !projection.Filterable || projection.FilterDisabledReason != "" {
				t.Fatalf("expected projections untouched in %s", capability.ID)
			}
		}
	}
}

func TestInjectFilter(t *testing.T) {
	rule := activeRule(model.RuleTypeInjectFilter, 10, []string{classEnterprise}, map[string]any{
		"projection_uri": predSalary,
		"operator":       "lt",
		"value":          1000,
	})
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	if got := findCapability(enhanced, enterpriseCapID).RequiredFilters; !reflect.DeepEqual(got, []string{predSalary}) {
		t.Fatalf("expected required filter on enterprise, got %v", got)
	}
	if got := findCapability(enhanced, employeeCapID).RequiredFilters; len(got) != 0 {
		t.Fatalf("expected no required filter on employee, got %v", got)
	}
}

func TestInjectFilterNoTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeInjectFilter, 10, []string{testNS + "Missing"}, map[string]any{"projection_uri": predSalary}),
		activeRule(model.RuleTypeInjectFilter, 9, []string{classEnterprise}, nil),
	})
	for _, capability := range enhanced.Capabilities {
		if len(capability.RequiredFilters) != 0 {
			t.Fatalf("expected no required filters in %s, got %v", capability.ID, capability.RequiredFilters)
		}
	}
}

func TestAddProjection(t *testing.T) {
	rule := activeRule(model.RuleTypeAddProjection, 10, nil, map[string]any{
		"capability_class": classEnterprise,
		"predicate_uri":    predEmail,
		"column":           "contact_email",
		"datatype":         "http://www.w3.org/2001/XMLSchema#string",
	})
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	enterprise := findCapability(enhanced, enterpriseCapID)
	if predicates := projectionPredicates(*enterprise); !reflect.DeepEqual(predicates, []string{predName, predSalary, predEmail}) {
		t.Fatalf("expected email added to enterprise, got %v", predicates)
	}
	added := enterprise.Projections[2]
	if added.Name != "email" || !added.Filterable || added.BindingID == "" || added.DatatypeURI == "" {
		t.Fatalf("unexpected added projection: %+v", added)
	}
	if got := findCapability(enhanced, employeeCapID).Projections; len(got) != 2 {
		t.Fatalf("expected employee unchanged, got %+v", got)
	}
	if got := enhanced.AppliedRules[0].Affected; !reflect.DeepEqual(got, []string{predEmail}) {
		t.Fatalf("expected affected [%s], got %v", predEmail, got)
	}
}

func TestAddProjectionStableID(t *testing.T) {
	rule := activeRule(model.RuleTypeAddProjection, 10, nil, map[string]any{
		"capability_class": classEnterprise,
		"predicate_uri":    predEmail,
		"column":           "contact_email",
	})
	first := ApplyRules(testCatalog(), []model.Rule{rule})
	second := ApplyRules(testCatalog(), []model.Rule{rule})
	firstBinding := findCapability(first, enterpriseCapID).Projections[2].BindingID
	secondBinding := findCapability(second, enterpriseCapID).Projections[2].BindingID
	if firstBinding != secondBinding {
		t.Fatalf("expected stable binding ID, got %q and %q", firstBinding, secondBinding)
	}
}

func TestAddProjectionNoTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeAddProjection, 10, nil, map[string]any{
			"capability_class": testNS + "Missing",
			"predicate_uri":    predEmail,
			"column":           "contact_email",
		}),
	})
	for _, capability := range enhanced.Capabilities {
		if len(capability.Projections) != 2 {
			t.Fatalf("expected 2 projections in %s, got %d", capability.ID, len(capability.Projections))
		}
	}
}

func TestAddPath(t *testing.T) {
	predicate := testNS + "manages"
	rule := activeRule(model.RuleTypeAddPath, 10, nil, map[string]any{
		"from_class":    classEmployee,
		"to_class":      classEnterprise,
		"predicate_uri": predicate,
		"child_column":  "manager_id",
		"parent_column": "id",
	})
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	if len(enhanced.QueryPaths) != 2 {
		t.Fatalf("expected 2 query paths, got %d", len(enhanced.QueryPaths))
	}
	added := enhanced.QueryPaths[1]
	if added.PredicateURI != predicate || !added.Verified || added.ID == "" {
		t.Fatalf("unexpected added path: %+v", added)
	}
	if len(added.JoinConditions) != 1 || added.JoinConditions[0].ChildColumn != "manager_id" {
		t.Fatalf("unexpected join conditions: %+v", added.JoinConditions)
	}
	if got := findCapability(enhanced, employeeCapID).QueryPathIDs; !reflect.DeepEqual(got, []string{existingPathID, added.ID}) {
		t.Fatalf("expected new path linked to employee, got %v", got)
	}
}

func TestAddPathStableAndIdempotent(t *testing.T) {
	predicate := testNS + "manages"
	rule := activeRule(model.RuleTypeAddPath, 10, nil, map[string]any{
		"from_class":    classEmployee,
		"to_class":      classEnterprise,
		"predicate_uri": predicate,
	})
	first := ApplyRules(testCatalog(), []model.Rule{rule})
	second := ApplyRules(testCatalog(), []model.Rule{rule})
	if first.QueryPaths[1].ID != second.QueryPaths[1].ID {
		t.Fatalf("expected stable path ID, got %q and %q", first.QueryPaths[1].ID, second.QueryPaths[1].ID)
	}
	// Applying the same rule twice in one pass must not duplicate the path.
	combined := ApplyRules(testCatalog(), []model.Rule{rule, rule})
	if len(combined.QueryPaths) != 2 {
		t.Fatalf("expected idempotent add_path, got %d paths", len(combined.QueryPaths))
	}
}

func TestAddPathMissingConfig(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeAddPath, 10, nil, nil),
	})
	if len(enhanced.QueryPaths) != 1 {
		t.Fatalf("expected paths unchanged, got %d", len(enhanced.QueryPaths))
	}
}

func TestOverrideConstraintCapability(t *testing.T) {
	rule := activeRule(model.RuleTypeOverrideConstraint, 10, nil, map[string]any{
		"target_id": enterpriseCapID,
		"field":     "mapping_valid",
		"value":     true,
	})
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	if !findCapability(enhanced, enterpriseCapID).Verification.MappingValid {
		t.Fatal("expected mapping_valid overridden to true")
	}
	if findCapability(enhanced, employeeCapID).Verification.MappingValid {
		t.Fatal("expected employee verification unchanged")
	}
}

func TestOverrideConstraintPath(t *testing.T) {
	rule := activeRule(model.RuleTypeOverrideConstraint, 10, nil, map[string]any{
		"target_id": existingPathID,
		"field":     "verified",
		"value":     false,
	})
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	if enhanced.QueryPaths[0].Verified {
		t.Fatal("expected path verified overridden to false")
	}
}

func TestOverrideConstraintUnknownTarget(t *testing.T) {
	catalog := testCatalog()
	enhanced := ApplyRules(catalog, []model.Rule{
		activeRule(model.RuleTypeOverrideConstraint, 10, nil, map[string]any{
			"target_id": "capability:missing",
			"field":     "mapping_valid",
			"value":     true,
		}),
	})
	if !reflect.DeepEqual(catalog.Capabilities, enhanced.Capabilities) || !reflect.DeepEqual(catalog.QueryPaths, enhanced.QueryPaths) {
		t.Fatal("expected capabilities and paths unchanged for unknown target")
	}
}

func TestPriorityOrdering(t *testing.T) {
	low := activeRule(model.RuleTypeHideProjection, 1, []string{predSalary}, nil)
	low.Name = "low"
	low.ID = "rule_low"
	high := activeRule(model.RuleTypeForbidFilter, 100, []string{predName}, map[string]any{"reason": "x"})
	high.Name = "high"
	high.ID = "rule_high"
	enhanced := ApplyRules(testCatalog(), []model.Rule{low, high})
	if len(enhanced.AppliedRules) != 2 {
		t.Fatalf("expected 2 applied rules, got %d", len(enhanced.AppliedRules))
	}
	if enhanced.AppliedRules[0].RuleID != "rule_high" || enhanced.AppliedRules[1].RuleID != "rule_low" {
		t.Fatalf("expected priority-descending order, got %+v", enhanced.AppliedRules)
	}
}

func TestNarrowingBeatsExtensionProjection(t *testing.T) {
	add := activeRule(model.RuleTypeAddProjection, 100, nil, map[string]any{
		"capability_class": classEnterprise,
		"predicate_uri":    predEmail,
		"column":           "contact_email",
	})
	hide := activeRule(model.RuleTypeHideProjection, 1, []string{predEmail}, nil)

	// hide wins even though its priority number is lower than add's.
	for _, rules := range [][]model.Rule{{add, hide}, {hide, add}} {
		enhanced := ApplyRules(testCatalog(), rules)
		for _, capability := range enhanced.Capabilities {
			for _, projection := range capability.Projections {
				if projection.PredicateURI == predEmail {
					t.Fatalf("expected email hidden regardless of priority, found in %s", capability.ID)
				}
			}
		}
	}
}

func TestNarrowingBeatsExtensionPath(t *testing.T) {
	add := activeRule(model.RuleTypeAddPath, 100, nil, map[string]any{
		"from_class":    classEmployee,
		"to_class":      classEnterprise,
		"predicate_uri": predWorksFor,
	})
	hide := activeRule(model.RuleTypeHidePath, 1, []string{predWorksFor}, nil)

	for _, rules := range [][]model.Rule{{add, hide}, {hide, add}} {
		enhanced := ApplyRules(testCatalog(), rules)
		if len(enhanced.QueryPaths) != 0 {
			t.Fatalf("expected worksFor path hidden, got %+v", enhanced.QueryPaths)
		}
		if got := findCapability(enhanced, employeeCapID).QueryPathIDs; len(got) != 0 {
			t.Fatalf("expected no path IDs on employee, got %v", got)
		}
	}
}

func TestApplyRulesDoesNotMutateInput(t *testing.T) {
	catalog := testCatalog()
	original := deepCopyCatalog(catalog)
	rules := []model.Rule{
		activeRule(model.RuleTypeHideProjection, 10, []string{predSalary}, nil),
		activeRule(model.RuleTypeHidePath, 9, []string{predWorksFor}, nil),
		activeRule(model.RuleTypeAddProjection, 8, nil, map[string]any{
			"capability_class": classEnterprise,
			"predicate_uri":    predEmail,
			"column":           "contact_email",
		}),
		activeRule(model.RuleTypeHideCapability, 7, []string{classEmployee}, nil),
	}
	enhanced := ApplyRules(catalog, rules)
	if !reflect.DeepEqual(catalog, original) {
		t.Fatal("ApplyRules mutated the input catalog")
	}
	if len(enhanced.Capabilities) != 1 {
		t.Fatalf("expected enhanced catalog to hide employee, got %d capabilities", len(enhanced.Capabilities))
	}
}

func TestApplyRulesConcurrentSafe(t *testing.T) {
	catalog := testCatalog()
	var wait sync.WaitGroup
	for i := 0; i < 8; i++ {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			rule := activeRule(model.RuleTypeHideProjection, i, []string{predSalary}, nil)
			enhanced := ApplyRules(catalog, []model.Rule{rule})
			for _, capability := range enhanced.Capabilities {
				if len(capability.Projections) != 1 {
					t.Errorf("unexpected projection count in %s", capability.ID)
				}
			}
		}(i)
	}
	wait.Wait()
	if len(testCatalog().Capabilities) != len(catalog.Capabilities) {
		t.Fatal("catalog changed under concurrent application")
	}
}

func TestAppliedRulesAudit(t *testing.T) {
	rule := activeRule(model.RuleTypeHideProjection, 10, []string{predSalary}, nil)
	rule.ID = "rule_audit"
	rule.Name = "hide salary"
	enhanced := ApplyRules(testCatalog(), []model.Rule{rule})
	if len(enhanced.AppliedRules) != 1 {
		t.Fatalf("expected 1 applied rule entry, got %d", len(enhanced.AppliedRules))
	}
	entry := enhanced.AppliedRules[0]
	if entry.RuleID != "rule_audit" || entry.RuleName != "hide salary" || entry.Type != string(model.RuleTypeHideProjection) {
		t.Fatalf("unexpected audit entry: %+v", entry)
	}
	if !reflect.DeepEqual(entry.Affected, []string{predSalary}) {
		t.Fatalf("expected affected URIs [%s], got %v", predSalary, entry.Affected)
	}
}

// fakeLister implements ActiveRuleLister for middleware tests.
type fakeLister struct {
	rules []model.Rule
	err   error
}

func (f fakeLister) ListActive(ctx context.Context) ([]model.Rule, error) {
	return f.rules, f.err
}

func TestEnhanceCatalogNilCatalog(t *testing.T) {
	if got := EnhanceCatalog(context.Background(), nil, fakeLister{}); got != nil {
		t.Fatalf("expected nil, got %+v", got)
	}
}

func TestEnhanceCatalogListerError(t *testing.T) {
	catalog := testCatalog()
	got := EnhanceCatalog(context.Background(), catalog, fakeLister{err: errors.New("boom")})
	if got != catalog {
		t.Fatal("expected the original catalog on lister error")
	}
}

func TestEnhanceCatalogNoRules(t *testing.T) {
	catalog := testCatalog()
	got := EnhanceCatalog(context.Background(), catalog, fakeLister{})
	if got != catalog {
		t.Fatal("expected the original catalog when no rules are active")
	}
}

func TestEnhanceCatalogAppliesRules(t *testing.T) {
	catalog := testCatalog()
	rules := []model.Rule{activeRule(model.RuleTypeHideProjection, 10, []string{predSalary}, nil)}
	got := EnhanceCatalog(context.Background(), catalog, fakeLister{rules: rules})
	if got == catalog {
		t.Fatal("expected an enhanced copy")
	}
	for _, capability := range got.Capabilities {
		if len(capability.Projections) != 1 {
			t.Fatalf("expected salary hidden in %s", capability.ID)
		}
	}
	// original untouched
	if len(catalog.Capabilities[0].Projections) != 2 {
		t.Fatal("EnhanceCatalog mutated the original catalog")
	}
}
