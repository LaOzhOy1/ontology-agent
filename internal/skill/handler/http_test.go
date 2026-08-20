package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentrunservice "ontofly/internal/agentrun/service"
	"ontofly/internal/skill/service"
)

func TestDebugHandlerUsesRegisteredOntologyTool(t *testing.T) {
	service := service.NewOntologyQuery(service.OntologyToolConfig{})
	handler := New(service, "test-key")
	body, err := json.Marshal(map[string]any{
		"tool":      "inspect_ontology",
		"arguments": map[string]any{"query": "企业"},
		"ontology": map[string]string{
			"file_name": "o.ttl",
			"content":   "@prefix ex: <http://example.com/> . ex:Enterprise a <http://www.w3.org/2002/07/owl#Class> . ex:name a <http://www.w3.org/2002/07/owl#DatatypeProperty> ; <http://www.w3.org/2000/01/rdf-schema#domain> ex:Enterprise .",
		},
		"mapping": map[string]string{
			"file_name": "m.ttl",
			"content":   "@prefix ex: <http://example.com/> . @prefix rr: <http://www.w3.org/ns/r2rml#> . <#EnterpriseMap> a rr:TriplesMap ; rr:logicalTable [ rr:tableName \"enterprise\" ] ; rr:subjectMap [ rr:template \"http://example.com/enterprise/{id}\" ; rr:class ex:Enterprise ] ; rr:predicateObjectMap [ rr:predicate ex:name ; rr:objectMap [ rr:column \"name\" ] ] .",
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/tools/debug", strings.NewReader(string(body)))
	request.Header.Set("X-API-Key", "test-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

type fakeMCPDebugger struct {
	tools        []agentrunservice.MCPTool
	calledWith   map[string]any
	calledTool   string
	calledServer string
}

func (f *fakeMCPDebugger) ListTools(_ context.Context, serverID string) ([]agentrunservice.MCPTool, error) {
	if serverID != "ontology-service" {
		return nil, nil
	}
	return f.tools, nil
}

func (f *fakeMCPDebugger) CallTool(_ context.Context, serverID string, name string, arguments map[string]any) (string, error) {
	f.calledServer = serverID
	f.calledTool = name
	f.calledWith = arguments
	return `{"ok":true}`, nil
}

func TestDebugHandlerRoutesMCPToolWithBindingInjection(t *testing.T) {
	fake := &fakeMCPDebugger{tools: []agentrunservice.MCPTool{{
		Name: "get_query_context",
		InputSchema: map[string]any{"properties": map[string]any{
			"ontology_id": map[string]any{"type": "string"},
			"mapping_ids": map[string]any{"type": "array"},
			"question":    map[string]any{"type": "string"},
		}},
	}}}
	handler := New(service.NewOntologyQuery(service.OntologyToolConfig{}), "test-key", fake)
	body, err := json.Marshal(map[string]any{
		"tool":      "get_query_context",
		"server_id": "ontology-service",
		"arguments": map[string]any{"question": "茅台的注册资本"},
		"ontology_binding": map[string]any{
			"ontology_id": "ontobiz-enterprise",
			"mapping_ids": []string{"map:a"},
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/tools/debug", strings.NewReader(string(body)))
	request.Header.Set("X-API-Key", "test-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if fake.calledTool != "get_query_context" || fake.calledServer != "ontology-service" {
		t.Fatalf("call routed to %s/%s", fake.calledServer, fake.calledTool)
	}
	if fake.calledWith["question"] != "茅台的注册资本" {
		t.Fatalf("question arg = %#v", fake.calledWith["question"])
	}
	if fake.calledWith["ontology_id"] != "ontobiz-enterprise" {
		t.Fatalf("ontology_id not injected: %#v", fake.calledWith)
	}
	mappingIDs, ok := fake.calledWith["mapping_ids"].([]string)
	if !ok || len(mappingIDs) != 1 || mappingIDs[0] != "map:a" {
		t.Fatalf("mapping_ids not injected: %#v", fake.calledWith)
	}
}

func TestDebugHandlerRejectsUnknownMCPTool(t *testing.T) {
	fake := &fakeMCPDebugger{tools: []agentrunservice.MCPTool{{Name: "get_query_context", InputSchema: map[string]any{}}}}
	handler := New(service.NewOntologyQuery(service.OntologyToolConfig{}), "test-key", fake)
	body, _ := json.Marshal(map[string]any{
		"tool":      "missing_tool",
		"server_id": "ontology-service",
		"arguments": map[string]any{},
	})
	request := httptest.NewRequest(http.MethodPost, "/tools/debug", strings.NewReader(string(body)))
	request.Header.Set("X-API-Key", "test-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	if !strings.Contains(response.Body.String(), "missing_tool") || !strings.Contains(response.Body.String(), "not found") {
		t.Fatalf("body = %s", response.Body.String())
	}
}
