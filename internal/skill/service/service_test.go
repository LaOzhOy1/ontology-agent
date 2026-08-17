package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentmodel "ontofly/internal/agentdsl/model"
	ontologymodel "ontofly/internal/ontology/model"
	"ontofly/internal/skill/dto"
)

const testOntology = `@prefix : <http://ontofly.dev/ontology/> .
@prefix owl: <http://www.w3.org/2002/07/owl#> .
@prefix rdfs: <http://www.w3.org/2000/01/rdf-schema#> .
:Enterprise a owl:Class ; rdfs:label "企业" .
:entity_name a owl:DatatypeProperty ; rdfs:label "企业名称" ; rdfs:domain :Enterprise .`

const testMapping = `@prefix : <http://ontofly.dev/ontology/> .
@prefix rr: <http://www.w3.org/ns/r2rml#> .
<#EnterpriseMap> a rr:TriplesMap ;
  rr:subjectMap [ rr:class :Enterprise ] ;
  rr:predicateObjectMap [ rr:predicate :entity_name ] .`

func TestDefaultRegistryContainsOnlyOntologyQuerySkill(t *testing.T) {
	service := NewOntologyQuery(OntologyToolConfig{})
	ids := service.IDs()
	if len(ids) != 1 || ids[0] != "ontology_query" {
		t.Fatalf("IDs = %#v, want ontology_query", ids)
	}
	tools, err := service.ListAllowed(context.Background(), ids)
	if err != nil {
		t.Fatalf("ListAllowed returned error: %v", err)
	}
	want := []string{"resolve_entity", "inspect_ontology", "query_ontology"}
	if len(tools) != len(want) {
		t.Fatalf("tools = %#v", tools)
	}
	for index := range want {
		if tools[index].Name != want[index] {
			t.Fatalf("tool %d = %q, want %q", index, tools[index].Name, want[index])
		}
	}
}

func TestDispatchInspectOntologyUsesTrustedRuntimeArtifacts(t *testing.T) {
	service := NewOntologyQuery(OntologyToolConfig{})
	catalog := &ontologymodel.CapabilityCatalog{
		SchemaVersion: "1", CompilerVersion: "test", OntologyID: "enterprise", Version: "1",
		OntologySHA256: "ontology-hash", MappingSHA256: "mapping-hash",
		Terms: []ontologymodel.SemanticTerm{
			{URI: "http://ontofly.dev/ontology/Enterprise", Kind: "class", Label: "企业", Mapped: true},
			{URI: "http://ontofly.dev/ontology/entity_name", Kind: "datatype_property", Label: "企业名称", Domains: []string{"http://ontofly.dev/ontology/Enterprise"}, Mapped: true},
		},
		Capabilities: []ontologymodel.QueryCapability{
			{
				ID: "capability:enterprise", TriplesMapID: "map:enterprise", SubjectClassURI: "http://ontofly.dev/ontology/Enterprise",
				Projections:  []ontologymodel.CapabilityProjection{{Name: "entity_name", PredicateURI: "http://ontofly.dev/ontology/entity_name", Filterable: true}},
				Verification: ontologymodel.CapabilityVerification{MappingValid: true, DomainRangeValid: true},
			},
		},
	}
	response, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"ontology_query"},
		Name:            "inspect_ontology",
		Arguments:       map[string]any{"query": "企业名称"},
		Runtime:         dto.RuntimeContext{Capabilities: catalog},
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if !strings.Contains(response.Content, `"mode":"compiled_capabilities"`) ||
		!strings.Contains(response.Content, `"capability_id":"capability:enterprise"`) ||
		!strings.Contains(response.Content, `"subject_label":"企业"`) {
		t.Fatalf("content = %s", response.Content)
	}
}

func TestDispatchRejectsToolOutsideBoundSkill(t *testing.T) {
	service := NewOntologyQuery(OntologyToolConfig{})
	_, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"ontology_query"}, Name: "echo", Arguments: map[string]any{},
	})
	if err == nil || !strings.Contains(err.Error(), "not bound") {
		t.Fatalf("error = %v, want not bound", err)
	}
}

func TestOntologyQueryInstructionsAreInjectable(t *testing.T) {
	service := NewOntologyQuery(OntologyToolConfig{})
	instructions, err := service.InstructionsAllowed(context.Background(), []string{"ontology_query"})
	if err != nil {
		t.Fatalf("InstructionsAllowed returned error: %v", err)
	}
	if !strings.Contains(instructions, "resolve_entity") || !strings.Contains(instructions, "query_ontology") {
		t.Fatalf("instructions = %q", instructions)
	}
}

func TestDefaultDataQueryAgentArtifactsProduceMappedVocabulary(t *testing.T) {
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
	if definition.OntologyRef.Namespace != "default" || definition.OntologyRef.OntologyID != "ontobiz-enterprise" || definition.OntologyRef.Version != "1" {
		t.Fatalf("ontology_ref = %#v, want default/ontobiz-enterprise@1", definition.OntologyRef)
	}
	var entityResolution, queryPlan, validateQuery, executeQuery *agentmodel.Node
	for index := range definition.Nodes {
		switch definition.Nodes[index].ID {
		case "entity_resolution":
			entityResolution = &definition.Nodes[index]
		case "query_plan":
			queryPlan = &definition.Nodes[index]
		case "validate_query":
			validateQuery = &definition.Nodes[index]
		case "execute":
			executeQuery = &definition.Nodes[index]
		}
	}
	if entityResolution == nil || entityResolution.AgentConfig == nil {
		t.Fatal("default Agent is missing entity_resolution config")
	}
	entityConfig := entityResolution.AgentConfig
	if len(entityConfig.InputMappings) != 1 || entityConfig.InputMappings[0].Name != "entity_name" ||
		len(entityConfig.InputMappings[0].Selector) != 2 || entityConfig.InputMappings[0].Selector[0] != "sys" || entityConfig.InputMappings[0].Selector[1] != "input" {
		t.Fatalf("entity_resolution input mappings = %#v, want entity_name from sys.input", entityConfig.InputMappings)
	}
	entityNamesSchema, ok := entityConfig.StructuredOutput.Schema.Properties["entity_names"]
	if !entityConfig.StructuredOutput.Enabled || !ok || entityNamesSchema.Type != "list" || entityNamesSchema.Items == nil || entityNamesSchema.Items.Type != "string" {
		t.Fatalf("entity_resolution structured output = %#v, want entity_names string list", entityConfig.StructuredOutput)
	}
	if !strings.Contains(entityConfig.SystemPrompt, `{"entity_names":["企业全称"]}`) || strings.Contains(entityConfig.SystemPrompt, "只输出 entity_names 数组") {
		t.Fatalf("entity_resolution prompt does not require the structured output object: %q", entityConfig.SystemPrompt)
	}
	if !entityConfig.MemoryConfig.Configured || entityConfig.MemoryConfig.Enabled {
		t.Fatalf("entity_resolution memory config = %#v, want explicitly disabled", entityConfig.MemoryConfig)
	}
	if queryPlan == nil || queryPlan.AgentConfig == nil || len(queryPlan.AgentConfig.InputMappings) < 2 {
		t.Fatal("default Agent is missing query_plan entity_names binding")
	}
	entityNamesBinding := queryPlan.AgentConfig.InputMappings[1]
	if entityNamesBinding.Name != "entity_names" || len(entityNamesBinding.Selector) != 3 ||
		entityNamesBinding.Selector[0] != "entity_resolution" || entityNamesBinding.Selector[1] != "structured_output" || entityNamesBinding.Selector[2] != "entity_names" {
		t.Fatalf("query_plan entity_names binding = %#v", entityNamesBinding)
	}
	capabilitySchema, ok := queryPlan.AgentConfig.StructuredOutput.Schema.Properties["capability_id"]
	if !ok || capabilitySchema.Type != "string" {
		t.Fatalf("query_plan structured output = %#v, want capability_id string", queryPlan.AgentConfig.StructuredOutput)
	}
	if strings.Contains(queryPlan.AgentConfig.SystemPrompt, "semantic_context.matches") ||
		!strings.Contains(queryPlan.AgentConfig.SystemPrompt, "semantic_context.capabilities") {
		t.Fatalf("query_plan prompt does not require compiled capabilities: %q", queryPlan.AgentConfig.SystemPrompt)
	}
	assertToolBinding(t, validateQuery, "capability_id", agentmodel.Selector{"query_plan", "structured_output", "capability_id"})
	assertToolBinding(t, executeQuery, "capability_id", agentmodel.Selector{"validate_query", "data", "capability_id"})
	// Note: The default agent JSON still contains ontology_file/mapping_file for
	// development convenience, but production agents should use ontology_ref + compiled capabilities.
	// The vocabulary count check is removed because buildOntologyIndex fallback was eliminated.
}

func assertToolBinding(t *testing.T, node *agentmodel.Node, name string, want agentmodel.Selector) {
	t.Helper()
	if node == nil || node.ToolConfig == nil {
		t.Fatalf("tool node for %s binding is missing", name)
	}
	for _, binding := range node.ToolConfig.Inputs {
		if binding.Name == name {
			if len(binding.Selector) != len(want) {
				t.Fatalf("%s binding = %#v, want %#v", node.ID, binding.Selector, want)
			}
			for index := range want {
				if binding.Selector[index] != want[index] {
					t.Fatalf("%s binding = %#v, want %#v", node.ID, binding.Selector, want)
				}
			}
			return
		}
	}
	t.Fatalf("%s has no %s binding", node.ID, name)
}
