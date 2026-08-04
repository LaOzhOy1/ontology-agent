package uicatalog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndServeCatalog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "catalog.json")
	data := `{
  "default_locale":"zh-CN",
  "locales":[{"id":"zh-CN","label":"简体中文","short_label":"中"}],
  "application_types":[{"id":"chatflow","name":{"zh-CN":"Chatflow"},"description":{"zh-CN":"对话应用"}}],
  "node_types":[{"id":"agent","name":{"zh-CN":"Agent"},"description":{"zh-CN":"模型节点"}}],
  "skills":[{"id":"current_time","name":{"zh-CN":"当前时间"},"description":{"zh-CN":"返回时间"}}],
  "mcp_servers":[]
}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog, err := Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	handler := NewHandler("key", catalog)
	request := httptest.NewRequest(http.MethodGet, "/ui-catalog", nil)
	request.Header.Set("X-API-Key", "key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var payload Catalog
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Skills[0].Name["zh-CN"] != "当前时间" {
		t.Fatalf("unexpected payload: %#v", payload)
	}
}

func TestCatalogRejectsMissingDefaultLocaleCopy(t *testing.T) {
	catalog := Catalog{
		DefaultLocale: "zh-CN",
		Locales:       []Locale{{ID: "zh-CN", Label: "简体中文"}},
		Skills: []CatalogItem{{
			ID:          "current_time",
			Name:        LocalizedText{"en-US": "Current Time"},
			Description: LocalizedText{"en-US": "Returns time"},
		}},
	}
	if err := catalog.Validate(); err == nil {
		t.Fatal("Validate returned nil error")
	}
}

func TestCatalogHandlerRequiresAPIKey(t *testing.T) {
	handler := NewHandler("key", &Catalog{})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ui-catalog", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
}

func TestCatalogValidatesRuntimeBindings(t *testing.T) {
	catalog := Catalog{
		Skills:     []CatalogItem{{ID: "current_time"}},
		MCPServers: []MCPServer{{ID: "demo"}},
	}
	if err := catalog.ValidateBindings([]string{"current_time"}, []string{"demo"}); err != nil {
		t.Fatalf("ValidateBindings returned error: %v", err)
	}
	if err := catalog.ValidateBindings([]string{"current_time", "calculator"}, []string{"demo"}); err == nil {
		t.Fatal("ValidateBindings accepted a missing Skill presentation")
	}
	if err := catalog.ValidateBindings([]string{"current_time"}, nil); err == nil {
		t.Fatal("ValidateBindings accepted a stale MCP presentation")
	}
}
