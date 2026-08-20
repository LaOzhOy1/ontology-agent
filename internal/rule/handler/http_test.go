package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ontologymodel "ontofly/internal/ontology/model"
	"ontofly/internal/rule/model"
	"ontofly/internal/rule/repo"
)

// memoryRepository is an in-memory repo.Repository for handler tests.
type memoryRepository struct {
	rules  map[string]model.Rule
	nextID int
}

var _ repo.Repository = (*memoryRepository)(nil)

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{rules: map[string]model.Rule{}}
}

func (m *memoryRepository) List(ctx context.Context) ([]model.Rule, error) {
	_ = ctx
	rules := []model.Rule{}
	for _, rule := range m.rules {
		rules = append(rules, rule)
	}
	return rules, nil
}

func (m *memoryRepository) ListActive(ctx context.Context) ([]model.Rule, error) {
	rules, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	active := []model.Rule{}
	for _, rule := range rules {
		if rule.Status == model.RuleStatusActive {
			active = append(active, rule)
		}
	}
	return active, nil
}

func (m *memoryRepository) Get(ctx context.Context, id string) (*model.Rule, error) {
	_ = ctx
	rule, ok := m.rules[id]
	if !ok {
		return nil, fmt.Errorf("rule %q not found", id)
	}
	return &rule, nil
}

func (m *memoryRepository) Create(ctx context.Context, rule *model.Rule) error {
	_ = ctx
	m.nextID++
	rule.ID = fmt.Sprintf("rule_%08x", m.nextID)
	rule.CreatedAt = time.Now().UTC()
	rule.UpdatedAt = rule.CreatedAt
	m.rules[rule.ID] = *rule
	return nil
}

func (m *memoryRepository) Update(ctx context.Context, rule *model.Rule) error {
	_ = ctx
	existing, ok := m.rules[rule.ID]
	if !ok {
		return fmt.Errorf("rule %q not found", rule.ID)
	}
	rule.CreatedAt = existing.CreatedAt
	rule.UpdatedAt = time.Now().UTC()
	m.rules[rule.ID] = *rule
	return nil
}

func (m *memoryRepository) Delete(ctx context.Context, id string) error {
	_ = ctx
	if _, ok := m.rules[id]; !ok {
		return fmt.Errorf("rule %q not found", id)
	}
	delete(m.rules, id)
	return nil
}

// fakeLoader returns a fixed capability catalog.
type fakeLoader struct {
	catalog *ontologymodel.CapabilityCatalog
}

func (f fakeLoader) GetCapabilities(ctx context.Context, namespace, ontologyID, version string) (*ontologymodel.CapabilityCatalog, error) {
	_ = ctx
	_ = namespace
	_ = version
	if f.catalog == nil || f.catalog.OntologyID != ontologyID {
		return nil, fmt.Errorf("ontology %q not found", ontologyID)
	}
	return f.catalog, nil
}

func testCatalog() *ontologymodel.CapabilityCatalog {
	return &ontologymodel.CapabilityCatalog{
		SchemaVersion: "1", CompilerVersion: "test", OntologyID: "enterprise", Version: "1",
		Capabilities: []ontologymodel.QueryCapability{{
			ID: "capability:enterprise", TriplesMapID: "map:enterprise", SubjectClassURI: "http://ontofly.dev/ontology/Enterprise",
			Projections: []ontologymodel.CapabilityProjection{
				{Name: "entity_name", PredicateURI: "http://ontofly.dev/ontology/entity_name", BindingID: "binding:name", Filterable: true},
				{Name: "salary", PredicateURI: "http://ontofly.dev/ontology/salary", BindingID: "binding:salary", Filterable: true},
			},
			Verification: ontologymodel.CapabilityVerification{MappingValid: true, DomainRangeValid: true},
		}},
		QueryPaths: []ontologymodel.QueryPath{{
			ID: "path:branch", PredicateURI: "http://ontofly.dev/ontology/has_branch",
			FromClassURI: "http://ontofly.dev/ontology/Enterprise", ToClassURI: "http://ontofly.dev/ontology/Branch", Verified: true,
		}},
	}
}

func newTestHandler() (*Handler, *memoryRepository) {
	repository := newMemoryRepository()
	return New(repository, fakeLoader{catalog: testCatalog()}, ""), repository
}

func doRequest(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeBody(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	payload := map[string]any{}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response %q: %v", response.Body.String(), err)
	}
	return payload
}

func TestListRules(t *testing.T) {
	handler, repository := newTestHandler()
	if err := repository.Create(context.Background(), &model.Rule{Name: "隐藏薪资", Type: model.RuleTypeHideProjection, Status: model.RuleStatusActive}); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	response := doRequest(t, handler, http.MethodGet, "/rules", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rules, ok := decodeBody(t, response)["rules"].([]any)
	if !ok || len(rules) != 1 {
		t.Fatalf("rules = %s", response.Body.String())
	}
}

func TestCreateRule(t *testing.T) {
	handler, _ := newTestHandler()
	cache := &stubCatalogInvalidator{}
	handler.WithCatalogInvalidator(cache)
	body := `{"name":"隐藏薪资","type":"hide_projection","target_iris":["http://ontofly.dev/ontology/salary"]}`
	response := doRequest(t, handler, http.MethodPost, "/rules", body)
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rule, ok := decodeBody(t, response)["rule"].(map[string]any)
	if !ok || rule["id"] == "" || rule["created_at"] == "" || rule["status"] != "active" {
		t.Fatalf("rule = %s", response.Body.String())
	}
	if cache.calls != 1 {
		t.Fatalf("cache invalidations = %d, want 1", cache.calls)
	}
}

func TestCreateAllowPathRule(t *testing.T) {
	handler, _ := newTestHandler()
	body := `{"name":"放行 hasPart 路径","type":"allow_path","target_ids":["path:employee_works_for"],"config":{"evidence":{"method":"sparql_execute","row_count":128}}}`
	response := doRequest(t, handler, http.MethodPost, "/rules", body)
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rule, ok := decodeBody(t, response)["rule"].(map[string]any)
	if !ok || rule["type"] != "allow_path" || rule["status"] != "active" {
		t.Fatalf("rule = %s", response.Body.String())
	}
}

func TestCreateRejectPathRule(t *testing.T) {
	handler, _ := newTestHandler()
	body := `{"name":"评审拒绝 has_branch 路径","type":"reject_path","target_ids":["path:branch"],"config":{"reason":"映射冗余产生的重复路径","suggested_fix":"清理 R2RML 映射"}}`
	response := doRequest(t, handler, http.MethodPost, "/rules", body)
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rule, ok := decodeBody(t, response)["rule"].(map[string]any)
	if !ok || rule["type"] != "reject_path" || rule["status"] != "active" {
		t.Fatalf("rule = %s", response.Body.String())
	}
}

type stubCatalogInvalidator struct {
	calls int
}

func (s *stubCatalogInvalidator) InvalidateAll() {
	s.calls++
}

func TestGetRule(t *testing.T) {
	handler, repository := newTestHandler()
	seed := model.Rule{Name: "隐藏薪资", Type: model.RuleTypeHideProjection, Status: model.RuleStatusActive}
	if err := repository.Create(context.Background(), &seed); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	response := doRequest(t, handler, http.MethodGet, "/rules/"+seed.ID, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rule, ok := decodeBody(t, response)["rule"].(map[string]any)
	if !ok || rule["id"] != seed.ID || rule["name"] != "隐藏薪资" {
		t.Fatalf("rule = %s", response.Body.String())
	}
}

func TestUpdateRule(t *testing.T) {
	handler, repository := newTestHandler()
	seed := model.Rule{Name: "隐藏薪资", Type: model.RuleTypeHideProjection, Status: model.RuleStatusActive}
	if err := repository.Create(context.Background(), &seed); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	body := `{"name":"隐藏薪资与奖金","type":"hide_projection","status":"active","target_iris":["http://ontofly.dev/ontology/salary"]}`
	response := doRequest(t, handler, http.MethodPut, "/rules/"+seed.ID, body)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rule, ok := decodeBody(t, response)["rule"].(map[string]any)
	if !ok || rule["name"] != "隐藏薪资与奖金" || rule["id"] != seed.ID {
		t.Fatalf("rule = %s", response.Body.String())
	}
}

func TestDeleteRule(t *testing.T) {
	handler, repository := newTestHandler()
	seed := model.Rule{Name: "隐藏薪资", Type: model.RuleTypeHideProjection, Status: model.RuleStatusActive}
	if err := repository.Create(context.Background(), &seed); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	response := doRequest(t, handler, http.MethodDelete, "/rules/"+seed.ID, "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if get := doRequest(t, handler, http.MethodGet, "/rules/"+seed.ID, ""); get.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d", get.Code)
	}
}

func TestToggleRule(t *testing.T) {
	handler, repository := newTestHandler()
	seed := model.Rule{Name: "隐藏薪资", Type: model.RuleTypeHideProjection, Status: model.RuleStatusActive}
	if err := repository.Create(context.Background(), &seed); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	response := doRequest(t, handler, http.MethodPost, "/rules/"+seed.ID+"/toggle", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	rule, ok := decodeBody(t, response)["rule"].(map[string]any)
	if !ok || rule["status"] != "inactive" {
		t.Fatalf("rule = %s", response.Body.String())
	}
	again := doRequest(t, handler, http.MethodPost, "/rules/"+seed.ID+"/toggle", "")
	if rule, ok := decodeBody(t, again)["rule"].(map[string]any); !ok || rule["status"] != "active" {
		t.Fatalf("rule after second toggle = %s", again.Body.String())
	}
}

func TestPreviewRule(t *testing.T) {
	handler, _ := newTestHandler()
	body := `{
  "ontology_id": "enterprise",
  "rule": {"name":"隐藏薪资","type":"hide_projection","target_iris":["http://ontofly.dev/ontology/salary"]}
}`
	response := doRequest(t, handler, http.MethodPost, "/rules/preview", body)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	payload := decodeBody(t, response)
	capabilities, ok := payload["affected_capabilities"].([]any)
	if !ok || len(capabilities) != 1 {
		t.Fatalf("affected_capabilities = %s", response.Body.String())
	}
	entry, ok := capabilities[0].(map[string]any)
	if !ok || entry["id"] != "capability:enterprise" || entry["uri"] != "http://ontofly.dev/ontology/Enterprise" {
		t.Fatalf("affected capability = %s", response.Body.String())
	}
	changes, ok := entry["changes"].([]any)
	if !ok || len(changes) != 1 || !strings.Contains(changes[0].(string), "salary") || !strings.Contains(changes[0].(string), "hidden") {
		t.Fatalf("changes = %s", response.Body.String())
	}
	if paths, ok := payload["affected_paths"].([]any); !ok || len(paths) != 0 {
		t.Fatalf("affected_paths = %s", response.Body.String())
	}
	// Preview must not persist the temporary rule.
	if list := doRequest(t, handler, http.MethodGet, "/rules", ""); !strings.Contains(list.Body.String(), `"rules":[]`) {
		t.Fatalf("preview persisted a rule: %s", list.Body.String())
	}
}

func TestUnauthorizedWhenAPIKeyConfigured(t *testing.T) {
	repository := newMemoryRepository()
	handler := New(repository, fakeLoader{catalog: testCatalog()}, "secret")
	response := doRequest(t, handler, http.MethodGet, "/rules", "")
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodGet, "/rules", nil)
	request.Header.Set("X-API-Key", "secret")
	authorized := httptest.NewRecorder()
	handler.ServeHTTP(authorized, request)
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorized status = %d", authorized.Code)
	}
}
