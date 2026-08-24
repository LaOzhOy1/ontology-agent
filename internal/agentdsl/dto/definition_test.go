package dto

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentDefinitionOntologyBindingRoundTrip(t *testing.T) {
	definition := AgentDefinition{
		ID: "agent-a",
		OntologyBinding: &OntologyBinding{
			OntologyID: "ontobiz-enterprise",
			Version:    "1",
			MappingIDs: []string{"mapping-a", "mapping-b"},
		},
		Nodes: []Node{},
		Edges: []Edge{},
	}

	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded AgentDefinition
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	binding := decoded.OntologyBinding
	if binding == nil {
		t.Fatalf("ontology_binding lost in round trip: %s", data)
	}
	if binding.OntologyID != "ontobiz-enterprise" || binding.Version != "1" {
		t.Fatalf("binding = %#v", binding)
	}
	if len(binding.MappingIDs) != 2 || binding.MappingIDs[0] != "mapping-a" || binding.MappingIDs[1] != "mapping-b" {
		t.Fatalf("mapping_ids = %#v", binding.MappingIDs)
	}
}

func TestOntologyBindingOmitsEmptyOptionalFields(t *testing.T) {
	data, err := json.Marshal(AgentDefinition{
		ID:              "agent-a",
		OntologyBinding: &OntologyBinding{OntologyID: "ontobiz-enterprise"},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, `"ontology_id":"ontobiz-enterprise"`) {
		t.Fatalf("ontology_id missing: %s", text)
	}
	if strings.Contains(text, `"version"`) || strings.Contains(text, `"mapping_ids"`) {
		t.Fatalf("optional fields should be omitted: %s", text)
	}
}

func TestAgentDefinitionOmitsMissingOntologyBinding(t *testing.T) {
	data, err := json.Marshal(AgentDefinition{ID: "agent-a"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(data), "ontology_binding") {
		t.Fatalf("ontology_binding should be omitted when nil: %s", data)
	}
}

func TestAgentDefinitionUnmarshalsOntologyBindingFromJSON(t *testing.T) {
	raw := `{
		"id": "agent-a",
		"ontology_binding": {
			"ontology_id": "ontobiz-enterprise",
			"mapping_ids": ["mapping-a"]
		},
		"nodes": [],
		"edges": []
	}`
	var definition AgentDefinition
	if err := json.Unmarshal([]byte(raw), &definition); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if definition.OntologyBinding == nil ||
		definition.OntologyBinding.OntologyID != "ontobiz-enterprise" ||
		len(definition.OntologyBinding.MappingIDs) != 1 {
		t.Fatalf("ontology_binding = %#v", definition.OntologyBinding)
	}
	if definition.OntologyBinding.Version != "" {
		t.Fatalf("version = %q, want empty", definition.OntologyBinding.Version)
	}
}

func TestAgentDefinitionFundaryPipelineRoundTrip(t *testing.T) {
	definition := AgentDefinition{
		ID: "agent-a",
		FundaryPipeline: &FundaryPipelineBinding{
			PipelineID: "pipeline-a",
			SchemaID:   "schema-a",
		},
		Nodes: []Node{},
		Edges: []Edge{},
	}
	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded AgentDefinition
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.FundaryPipeline == nil ||
		decoded.FundaryPipeline.PipelineID != "pipeline-a" ||
		decoded.FundaryPipeline.SchemaID != "schema-a" {
		t.Fatalf("fundary_pipeline = %#v", decoded.FundaryPipeline)
	}
}

func TestAgentDefinitionGroupsRoundTrip(t *testing.T) {
	definition := AgentDefinition{
		ID:     "agent-a",
		Groups: []Group{{ID: "g1", Name: "准备阶段", X: 10, Y: 20, Width: 480, Height: 320}},
		Nodes:  []Node{},
		Edges:  []Edge{},
	}

	data, err := json.Marshal(definition)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded AgentDefinition
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(decoded.Groups) != 1 || decoded.Groups[0].Name != "准备阶段" || decoded.Groups[0].Width != 480 {
		t.Fatalf("groups lost in round trip: %s", data)
	}

	empty, err := json.Marshal(AgentDefinition{ID: "agent-a"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(empty), "groups") {
		t.Fatalf("groups should be omitted when empty: %s", empty)
	}
}
