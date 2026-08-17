package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ontofly/internal/skill/service"
)

func TestDebugHandlerUsesRegisteredOntologyTool(t *testing.T) {
	service := service.NewOntologyQuery(service.OntologyToolConfig{})
	handler := New(service, "test-key")
	request := httptest.NewRequest(http.MethodPost, "/tools/debug", strings.NewReader(`{"tool":"inspect_ontology","arguments":{"query":"企业"},"ontology":{"file_name":"o.ttl","content":"@prefix ex: <http://example.com/> . ex:Enterprise a <http://www.w3.org/2002/07/owl#Class> ."},"mapping":{"file_name":"m.ttl","content":"@prefix rr: <http://www.w3.org/ns/r2rml#> ."}}`))
	request.Header.Set("X-API-Key", "test-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}
