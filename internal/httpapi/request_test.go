package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/tenancy"
)

func TestRequestIDMiddleware(t *testing.T) {
	var observed string
	handler := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed = RequestIDFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(RequestIDHeader, "client-request-123")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if observed != "client-request-123" {
		t.Fatalf("observed request id = %q", observed)
	}
	if got := response.Header().Get(RequestIDHeader); got != observed {
		t.Fatalf("response request id = %q, want %q", got, observed)
	}
}

func TestRequestIDMiddlewareReplacesInvalidValue(t *testing.T) {
	handler := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(RequestIDHeader, "bad id with spaces")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	got := response.Header().Get(RequestIDHeader)
	if got == "" || got == "bad id with spaces" || !validRequestID(got) {
		t.Fatalf("invalid generated request id %q", got)
	}
}

func TestWriteError(t *testing.T) {
	handler := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, http.StatusNotFound, CodeNotFound, "resource not found")
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(RequestIDHeader, "request-123")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d", response.Code)
	}
	var payload ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if payload.Error.Code != CodeNotFound ||
		payload.Error.Message != "resource not found" ||
		payload.Error.RequestID != "request-123" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestWriteServiceError(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{name: "unauthenticated", err: tenancy.ErrUnauthenticated, status: http.StatusUnauthorized, code: CodeUnauthorized},
		{name: "forbidden", err: tenancy.ErrForbidden, status: http.StatusForbidden, code: CodeForbidden},
		{name: "not found wrapped", err: errors.Join(errors.New("lookup failed"), tenancy.ErrNotFound), status: http.StatusNotFound, code: CodeNotFound},
		{name: "conflict", err: tenancy.ErrConflict, status: http.StatusConflict, code: CodeConflict},
		{name: "internal", err: errors.New("database password must not leak"), status: http.StatusInternalServerError, code: CodeInternal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				WriteServiceError(w, r, tc.err)
			}))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d", response.Code, tc.status)
			}
			var payload ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if payload.Error.Code != tc.code {
				t.Fatalf("code = %q, want %q", payload.Error.Code, tc.code)
			}
			if tc.code == CodeInternal && payload.Error.Message != "internal server error" {
				t.Fatalf("internal message leaked: %q", payload.Error.Message)
			}
		})
	}
}
