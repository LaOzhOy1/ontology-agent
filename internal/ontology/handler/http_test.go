package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ontofly/internal/ontology/model"
	"ontofly/internal/ontology/service"
	rulemodel "ontofly/internal/rule/model"
)

func TestHandlerIngestAndList(t *testing.T) {
	backend := &stubService{}
	cache := &stubCatalogInvalidator{}
	handler := New(backend, "secret").WithCatalogInvalidator(cache)
	body := `{"ontology_id":"business","ontology":{"file_name":"o.ttl","content":"ontology"},"mapping":{"file_name":"m.ttl","content":"mapping"}}`
	request := httptest.NewRequest(http.MethodPost, "/ontologies/ingest", strings.NewReader(body))
	request.Header.Set("X-API-Key", "secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || backend.ingested.OntologyID != "business" {
		t.Fatalf("response=%d %s request=%#v", response.Code, response.Body.String(), backend.ingested)
	}
	if cache.calls != 1 {
		t.Fatalf("cache invalidations = %d, want 1", cache.calls)
	}

	listRequest := httptest.NewRequest(http.MethodGet, "/ontologies?namespace=finance", nil)
	listRequest.Header.Set("X-API-Key", "secret")
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, listRequest)
	if listResponse.Code != http.StatusOK || backend.namespace != "finance" {
		t.Fatalf("list response=%d %s namespace=%q", listResponse.Code, listResponse.Body.String(), backend.namespace)
	}
}

type stubCatalogInvalidator struct {
	calls int
}

func (s *stubCatalogInvalidator) InvalidateOntology(string, string, string) {
	s.calls++
}

func TestHandlerRequiresAPIKey(t *testing.T) {
	response := httptest.NewRecorder()
	New(&stubService{}, "secret").ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ontologies", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestHandlerReturnsCompiledCapabilities(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/ontologies/business/capabilities?namespace=default&version=1", nil)
	request.Header.Set("X-API-Key", "secret")
	response := httptest.NewRecorder()
	New(&stubService{}, "secret").ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"id":"capability:test"`) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}

func TestHandlerApplyRulesEnhancesCapabilities(t *testing.T) {
	lister := &stubRuleLister{rules: []rulemodel.Rule{{
		ID:         "rule-hide",
		Name:       "hide test capability",
		Type:       rulemodel.RuleTypeHideCapability,
		Status:     rulemodel.RuleStatusActive,
		TargetIRIs: []string{"http://example.com/onto#Test"},
		TargetIDs:  []string{"capability:test"},
	}}}
	handler := New(&stubService{}, "secret").WithRuleLister(lister)

	// Without the flag the raw catalog is returned.
	plainRequest := httptest.NewRequest(http.MethodGet, "/ontologies/business/capabilities", nil)
	plainRequest.Header.Set("X-API-Key", "secret")
	plainResponse := httptest.NewRecorder()
	handler.ServeHTTP(plainResponse, plainRequest)
	if !strings.Contains(plainResponse.Body.String(), `"id":"capability:test"`) {
		t.Fatalf("plain response=%d %s", plainResponse.Code, plainResponse.Body.String())
	}

	// With apply_rules=true the hide_capability rule removes the capability
	// and the applied rule audit entry is present.
	request := httptest.NewRequest(http.MethodGet, "/ontologies/business/capabilities?apply_rules=true", nil)
	request.Header.Set("X-API-Key", "secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	body := response.Body.String()
	if response.Code != http.StatusOK || strings.Contains(body, `"id":"capability:test"`) || !strings.Contains(body, `"rule_id":"rule-hide"`) {
		t.Fatalf("enhanced response=%d %s", response.Code, body)
	}
}

type stubRuleLister struct {
	rules []rulemodel.Rule
}

func (s *stubRuleLister) ListActive(context.Context) ([]rulemodel.Rule, error) {
	return s.rules, nil
}

type stubService struct {
	ingested  service.IngestRequest
	namespace string
}

func (s *stubService) Ingest(_ context.Context, request service.IngestRequest) (*model.Record, error) {
	s.ingested = request
	return &model.Record{OntologyID: request.OntologyID, Status: model.StatusPublished}, nil
}

func (s *stubService) List(_ context.Context, namespace string) ([]model.Record, error) {
	s.namespace = namespace
	return []model.Record{{OntologyID: "business", UpdatedAt: time.Now()}}, nil
}

func (s *stubService) Get(context.Context, string, string, string) (*model.Record, error) {
	return &model.Record{OntologyID: "business"}, nil
}

func (s *stubService) GetArtifacts(context.Context, string, string, string) (*model.ArtifactBundle, error) {
	return &model.ArtifactBundle{OntologyID: "business"}, nil
}

func (s *stubService) GetCapabilities(context.Context, string, string, string) (*model.CapabilityCatalog, error) {
	return &model.CapabilityCatalog{SchemaVersion: "1", Capabilities: []model.QueryCapability{{ID: "capability:test"}}}, nil
}
