package agentbuilder

import (
	"context"
	"testing"

	agentdto "ontofly/internal/agentdsl/dto"
	ontologymodel "ontofly/internal/ontology/model"
	rulemodel "ontofly/internal/rule/model"
	"ontofly/internal/uicatalog"
)

type fakeService struct {
	drafts      map[string]agentdto.AgentDefinition
	updateCount int
}

type fakeRuleRepository struct {
	created []rulemodel.Rule
}

type fakeOntologyLister struct {
	records []ontologymodel.Record
}

func (f fakeOntologyLister) List(context.Context, string) ([]ontologymodel.Record, error) {
	return append([]ontologymodel.Record(nil), f.records...), nil
}

func (f *fakeRuleRepository) List(context.Context) ([]rulemodel.Rule, error) {
	return append([]rulemodel.Rule(nil), f.created...), nil
}

func (f *fakeRuleRepository) Create(_ context.Context, rule *rulemodel.Rule) error {
	f.created = append(f.created, *rule)
	return nil
}

func (f *fakeService) GetDraft(_ context.Context, id string) (*agentdto.AgentDefinition, error) {
	definition := f.drafts[id]
	return &definition, nil
}
func (f *fakeService) GetRunnableDraft(ctx context.Context, id string) (*agentdto.AgentDefinition, error) {
	return f.GetDraft(ctx, id)
}
func (f *fakeService) UpdateDraft(_ context.Context, id string, request agentdto.UpdateDraftRequest) (*agentdto.AgentDefinition, error) {
	f.updateCount++
	request.Definition.ID = id
	f.drafts[id] = request.Definition
	return &request.Definition, nil
}
func (f *fakeService) Publish(_ context.Context, id string) (*agentdto.Version, error) {
	return &agentdto.Version{AgentID: id, State: "published"}, nil
}
func (f *fakeService) ListAgents(context.Context) ([]agentdto.AgentSummary, error) {
	return []agentdto.AgentSummary{{AgentID: "source", HasDraft: true}}, nil
}

func TestBuilderToolsSaveAndClone(t *testing.T) {
	service := &fakeService{drafts: map[string]agentdto.AgentDefinition{
		"source": {ID: "source", Nodes: []agentdto.Node{{ID: "trigger", Type: agentdto.NodeTypeTrigger}, {ID: "end", Type: agentdto.NodeTypeEnd}}, Edges: []agentdto.Edge{{From: "trigger", To: "end"}}},
	}}
	tools := Tools(service, &uicatalog.Catalog{})
	byName := map[string]interface {
		Call(context.Context, map[string]any) (any, error)
	}{}
	for _, item := range tools {
		byName[item.Definition().Name] = item
	}
	if _, err := byName["clone_agent"].Call(context.Background(), map[string]any{"source_id": "source", "new_id": "copy"}); err != nil {
		t.Fatal(err)
	}
	if service.drafts["copy"].ID != "copy" {
		t.Fatalf("clone id = %q", service.drafts["copy"].ID)
	}
	copyDefinition := service.drafts["copy"]
	copyDefinition.Nodes[0].ID = "changed"
	if service.drafts["source"].Nodes[0].ID != "trigger" {
		t.Fatalf("clone shares node storage with source: %#v", service.drafts["source"].Nodes)
	}
	result, err := byName["save_agent_draft"].Call(context.Background(), map[string]any{
		"agent_id": "saved",
		"definition": map[string]any{
			"id":    "ignored",
			"nodes": []any{map[string]any{"id": "trigger", "type": "trigger"}, map[string]any{"id": "end", "type": "end"}},
			"edges": []any{map[string]any{"from": "trigger", "to": "end"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["agent_id"] != "saved" || service.drafts["saved"].ID != "saved" {
		t.Fatalf("save result = %#v", result)
	}
}

func TestSaveAgentDraftPreservesExistingOntology(t *testing.T) {
	service := &fakeService{drafts: map[string]agentdto.AgentDefinition{
		"existing": {
			ID: "existing",
			OntologyBinding: &agentdto.OntologyBinding{
				OntologyID: "enterprise",
				Version:    "2",
				MappingIDs: []string{"enterprise-map"},
			},
			Nodes: []agentdto.Node{{ID: "trigger", Type: agentdto.NodeTypeTrigger}, {ID: "end", Type: agentdto.NodeTypeEnd}},
			Edges: []agentdto.Edge{{From: "trigger", To: "end"}},
		},
	}}
	save := builderTool(t, service, "save_agent_draft")
	_, err := save.Call(context.Background(), map[string]any{
		"agent_id": "existing",
		"definition": map[string]any{
			"id":    "existing",
			"nodes": []any{map[string]any{"id": "trigger", "type": "trigger"}, map[string]any{"id": "end", "type": "end"}},
			"edges": []any{map[string]any{"from": "trigger", "to": "end"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := service.drafts["existing"].OntologyBinding
	if binding == nil || binding.OntologyID != "enterprise" || binding.Version != "2" ||
		len(binding.MappingIDs) != 1 || binding.MappingIDs[0] != "enterprise-map" {
		t.Fatalf("ontology binding was not preserved: %#v", binding)
	}
}

func TestSaveAgentDraftPreservesExistingFundaryPipeline(t *testing.T) {
	service := &fakeService{drafts: map[string]agentdto.AgentDefinition{
		"existing": {
			ID:              "existing",
			FundaryPipeline: &agentdto.FundaryPipelineBinding{PipelineID: "pipeline-a", SchemaID: "schema-a"},
			Nodes:           []agentdto.Node{{ID: "trigger", Type: agentdto.NodeTypeTrigger}, {ID: "end", Type: agentdto.NodeTypeEnd}},
			Edges:           []agentdto.Edge{{From: "trigger", To: "end"}},
		},
	}}
	save := builderTool(t, service, "save_agent_draft")
	_, err := save.Call(context.Background(), map[string]any{
		"agent_id": "existing",
		"definition": map[string]any{
			"id":    "existing",
			"nodes": []any{map[string]any{"id": "trigger", "type": "trigger"}, map[string]any{"id": "end", "type": "end"}},
			"edges": []any{map[string]any{"from": "trigger", "to": "end"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := service.drafts["existing"].FundaryPipeline
	if binding == nil || binding.PipelineID != "pipeline-a" || binding.SchemaID != "schema-a" {
		t.Fatalf("fundary pipeline was not preserved: %#v", binding)
	}
}

func TestSaveAgentDraftRejectsOntologyChanges(t *testing.T) {
	service := &fakeService{drafts: map[string]agentdto.AgentDefinition{
		"existing": {
			ID:              "existing",
			OntologyBinding: &agentdto.OntologyBinding{OntologyID: "enterprise", Version: "1"},
			Nodes:           []agentdto.Node{{ID: "trigger", Type: agentdto.NodeTypeTrigger}, {ID: "end", Type: agentdto.NodeTypeEnd}},
			Edges:           []agentdto.Edge{{From: "trigger", To: "end"}},
		},
	}}
	save := builderTool(t, service, "save_agent_draft")
	_, err := save.Call(context.Background(), map[string]any{
		"agent_id": "existing",
		"definition": map[string]any{
			"id":               "existing",
			"ontology_binding": map[string]any{"ontology_id": "replacement", "version": "1"},
			"nodes":            []any{map[string]any{"id": "trigger", "type": "trigger"}, map[string]any{"id": "end", "type": "end"}},
			"edges":            []any{map[string]any{"from": "trigger", "to": "end"}},
		},
	})
	if err == nil {
		t.Fatal("expected ontology change rejection")
	}
	if service.updateCount != 0 {
		t.Fatalf("ontology change reached UpdateDraft: %d updates", service.updateCount)
	}
}

func TestBuilderToolsReadAndUpdateOneNode(t *testing.T) {
	service := &fakeService{drafts: map[string]agentdto.AgentDefinition{
		"demo": {
			ID: "demo",
			Nodes: []agentdto.Node{
				{ID: "trigger", Type: agentdto.NodeTypeTrigger},
				{ID: "query_plan", Type: agentdto.NodeTypeAgent, AgentConfig: &agentdto.AgentConfig{Provider: "deepseek", ModelID: "deepseek-v4-pro"}},
				{ID: "end", Type: agentdto.NodeTypeEnd},
			},
			Edges: []agentdto.Edge{{From: "trigger", To: "query_plan"}, {From: "query_plan", To: "end"}},
		},
	}}
	tools := Tools(service, &uicatalog.Catalog{})
	byName := map[string]interface {
		Call(context.Context, map[string]any) (any, error)
	}{}
	for _, item := range tools {
		byName[item.Definition().Name] = item
	}

	read, err := byName["get_agent_node"].Call(context.Background(), map[string]any{
		"agent_id": "demo",
		"node_id":  "query_plan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if read.(map[string]any)["node"].(*agentdto.Node).ID != "query_plan" {
		t.Fatalf("read result = %#v", read)
	}

	noChange, err := byName["update_agent_node"].Call(context.Background(), map[string]any{
		"agent_id": "demo",
		"node_id":  "query_plan",
		"patch":    map[string]any{"agent_config": map[string]any{"enable_todo_list": false}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if noChange.(map[string]any)["changed"] != false || service.updateCount != 0 {
		t.Fatalf("no-op update result = %#v, updates = %d", noChange, service.updateCount)
	}

	changed, err := byName["update_agent_node"].Call(context.Background(), map[string]any{
		"agent_id": "demo",
		"node_id":  "query_plan",
		"patch":    map[string]any{"agent_config": map[string]any{"enable_todo_list": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed.(map[string]any)["changed"] != true || service.updateCount != 1 {
		t.Fatalf("changed update result = %#v, updates = %d", changed, service.updateCount)
	}
	if !service.drafts["demo"].Nodes[1].AgentConfig.EnableTodoList {
		t.Fatalf("node patch was not stored: %#v", service.drafts["demo"].Nodes[1].AgentConfig)
	}
	if _, exists := changed.(map[string]any)["definition"]; exists {
		t.Fatalf("localized update returned the full definition: %#v", changed)
	}
}

func TestUpdateAgentNodeRejectsIdentityChanges(t *testing.T) {
	service := &fakeService{drafts: map[string]agentdto.AgentDefinition{
		"demo": {ID: "demo", Nodes: []agentdto.Node{{ID: "agent", Type: agentdto.NodeTypeAgent}}},
	}}
	tools := Tools(service, &uicatalog.Catalog{})
	for _, item := range tools {
		if item.Definition().Name != "update_agent_node" {
			continue
		}
		if _, err := item.Call(context.Background(), map[string]any{
			"agent_id": "demo",
			"node_id":  "agent",
			"patch":    map[string]any{"id": "other"},
		}); err == nil {
			t.Fatal("expected identity patch rejection")
		}
		return
	}
	t.Fatal("update_agent_node tool not registered")
}

func TestCreateRuleRejectsUnknownType(t *testing.T) {
	repository := &fakeRuleRepository{}
	tools := Tools(&fakeService{}, &uicatalog.Catalog{}, Dependencies{Rules: repository})
	var create interface {
		Call(context.Context, map[string]any) (any, error)
	}
	for _, item := range tools {
		if item.Definition().Name == "create_rule" {
			create = item
			break
		}
	}
	if create == nil {
		t.Fatal("create_rule tool not registered")
	}
	if _, err := create.Call(context.Background(), map[string]any{
		"rule": map[string]any{"name": "bad", "type": "made_up"},
	}); err == nil {
		t.Fatal("expected unsupported rule type error")
	}
	if len(repository.created) != 0 {
		t.Fatalf("invalid rule was stored: %#v", repository.created)
	}
}

func TestCreateRuleRejectsUnknownOntology(t *testing.T) {
	repository := &fakeRuleRepository{}
	tools := Tools(&fakeService{}, &uicatalog.Catalog{}, Dependencies{
		Rules: repository,
		Ontologies: fakeOntologyLister{records: []ontologymodel.Record{
			{OntologyID: "known"},
		}},
	})
	var create interface {
		Call(context.Context, map[string]any) (any, error)
	}
	for _, item := range tools {
		if item.Definition().Name == "create_rule" {
			create = item
			break
		}
	}
	if _, err := create.Call(context.Background(), map[string]any{
		"rule": map[string]any{
			"name":        "bad ontology",
			"type":        string(rulemodel.RuleTypeHideCapability),
			"ontology_id": "missing",
		},
	}); err == nil {
		t.Fatal("expected unknown ontology error")
	}
}

func builderTool(t *testing.T, service AgentService, name string) interface {
	Call(context.Context, map[string]any) (any, error)
} {
	t.Helper()
	for _, item := range Tools(service, &uicatalog.Catalog{}) {
		if item.Definition().Name == name {
			return item
		}
	}
	t.Fatalf("%s tool not registered", name)
	return nil
}
