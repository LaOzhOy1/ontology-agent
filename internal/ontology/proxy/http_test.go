package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/auth"
	"ontofly/internal/requestidentity"
)

func TestProxyRequiresAuthenticatedUser(t *testing.T) {
	handler := newTestProxy(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("upstream must not be called")
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/ontologies", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", response.Code)
	}
}

func TestProxyRequiresInternalAPIKey(t *testing.T) {
	if _, err := New(Config{BaseURL: "http://ontology-service:8081"}); err == nil {
		t.Fatal("New accepted an empty internal API key")
	}
}

func TestProxyAllowsUserReadsAndRewritesRequest(t *testing.T) {
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/ontologies/business/capabilities" || r.URL.RawQuery != "version=2" {
			t.Fatalf("upstream URL = %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		if r.Header.Get("X-API-Key") != "internal-key" {
			t.Fatalf("internal API key = %q", r.Header.Get("X-API-Key"))
		}
		for _, header := range []string{"Authorization", "Cookie", requestidentity.HeaderUsername, requestidentity.HeaderToken} {
			if value := r.Header.Get(header); value != "" {
				t.Fatalf("%s leaked upstream: %q", header, value)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	})
	handler := newTestProxyWithBasePath(t, upstream, "/internal")
	request := authenticatedRequest(http.MethodGet, "/api/ontologies/business/capabilities?version=2", "user")
	request.Header.Set("Authorization", "Bearer user-jwt")
	request.Header.Set("Cookie", "session=secret")
	request.Header.Set(requestidentity.HeaderUsername, "ada")
	request.Header.Set(requestidentity.HeaderToken, "user-jwt")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
}

func TestProxyRejectsUserWrites(t *testing.T) {
	handler := newTestProxy(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("upstream must not be called")
	}))
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, authenticatedRequest(method, "/api/rules", "user"))
		if response.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", method, response.Code)
		}
	}
}

func TestProxyAllowsAdminWrites(t *testing.T) {
	called := false
	handler := newTestProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost || r.URL.Path != "/ontologies/ingest" {
			t.Fatalf("upstream request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodPost, "/api/ontologies/ingest", "admin"))
	if response.Code != http.StatusCreated || !called {
		t.Fatalf("status = %d, called = %v", response.Code, called)
	}
}

func TestProxyAllowsPlatformAdminWrites(t *testing.T) {
	called := false
	handler := newTestProxy(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusCreated)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodPost, "/api/ontologies/ingest", "platform_admin"))
	if response.Code != http.StatusCreated || !called {
		t.Fatalf("status = %d, called = %v", response.Code, called)
	}
}

func newTestProxy(t *testing.T, upstream http.Handler) *Handler {
	t.Helper()
	return newTestProxyWithBasePath(t, upstream, "")
}

func newTestProxyWithBasePath(t *testing.T, upstream http.Handler, basePath string) *Handler {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	handler, err := New(Config{BaseURL: server.URL + basePath, APIKey: "internal-key"})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	return handler
}

func authenticatedRequest(method, target, role string) *http.Request {
	request := httptest.NewRequest(method, target, nil)
	user := &auth.UserContext{UserID: "user-1", Username: "ada", Role: role, RawToken: "jwt"}
	return request.WithContext(auth.ContextWithUser(context.Background(), user))
}
