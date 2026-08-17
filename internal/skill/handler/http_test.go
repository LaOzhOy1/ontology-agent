package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
