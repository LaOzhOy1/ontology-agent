package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ontofly/internal/agentdsl/dto"
	"ontofly/internal/auth"
	"ontofly/internal/httpapi"
	"ontofly/internal/tenancy"
)

type fakeAgentService struct {
	systemGetCalls int
	systemDraft    *dto.AgentDefinition
	err            error
}

func (f *fakeAgentService) CreateAgent(context.Context, dto.CreateAgentRequest) (*dto.AgentDefinition, error) {
	return nil, f.err
}
func (f *fakeAgentService) GetDraft(context.Context, string) (*dto.AgentDefinition, error) {
	return nil, f.err
}
func (f *fakeAgentService) UpdateDraft(context.Context, string, dto.UpdateDraftRequest) (*dto.AgentDefinition, error) {
	return nil, f.err
}
func (f *fakeAgentService) Publish(context.Context, string) (*dto.Version, error) {
	return nil, f.err
}
func (f *fakeAgentService) ListVersions(context.Context, string) ([]dto.Version, error) {
	return nil, f.err
}
func (f *fakeAgentService) Rollback(context.Context, string, dto.RollbackRequest) (*dto.AgentDefinition, error) {
	return nil, f.err
}
func (f *fakeAgentService) ArchiveAgent(context.Context, string) error { return f.err }
func (f *fakeAgentService) ListAgents(context.Context) ([]dto.AgentSummary, error) {
	return nil, f.err
}
func (f *fakeAgentService) GetSystemAgent(context.Context, string) (*dto.AgentDefinition, error) {
	f.systemGetCalls++
	if f.err != nil {
		return nil, f.err
	}
	return f.systemDraft, nil
}
func (f *fakeAgentService) UpdateSystemAgentDraft(
	context.Context,
	string,
	dto.UpdateDraftRequest,
) (*dto.AgentDefinition, error) {
	return f.systemDraft, f.err
}
func (f *fakeAgentService) PublishSystemAgent(context.Context, string) (*dto.Version, error) {
	return &dto.Version{AgentID: "agent-builder"}, f.err
}

func TestPlatformSystemAgentRouteRequiresPlatformAdmin(t *testing.T) {
	for _, role := range []string{tenancy.RoleUser, tenancy.RoleAdmin} {
		t.Run(role, func(t *testing.T) {
			service := &fakeAgentService{}
			handler := New(service, "")
			request := authenticatedRequest(http.MethodGet, "/platform/system-agents/agent-builder", role)
			recorder := serveWithRequestID(http.HandlerFunc(handler.ServePlatformHTTP), request)

			assertErrorEnvelope(t, recorder, http.StatusForbidden, httpapi.CodeForbidden, "request-platform-1")
			if service.systemGetCalls != 0 {
				t.Fatalf("system service calls = %d, want 0", service.systemGetCalls)
			}
		})
	}
}

func TestPlatformSystemAgentRouteAllowsPlatformAdmin(t *testing.T) {
	service := &fakeAgentService{systemDraft: &dto.AgentDefinition{ID: "agent-builder"}}
	handler := New(service, "")
	request := authenticatedRequest(http.MethodGet, "/platform/system-agents/agent-builder", tenancy.RolePlatformAdmin)
	recorder := serveWithRequestID(http.HandlerFunc(handler.ServePlatformHTTP), request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if service.systemGetCalls != 1 {
		t.Fatalf("system service calls = %d, want 1", service.systemGetCalls)
	}
}

func TestAgentErrorsUseStableEnvelope(t *testing.T) {
	tests := []struct {
		name       string
		serviceErr error
		status     int
		code       string
	}{
		{name: "not found", serviceErr: tenancy.ErrNotFound, status: http.StatusNotFound, code: httpapi.CodeNotFound},
		{name: "conflict", serviceErr: tenancy.ErrConflict, status: http.StatusConflict, code: httpapi.CodeConflict},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeAgentService{err: test.serviceErr}
			handler := New(service, "")
			request := authenticatedRequest(http.MethodGet, "/agents/known/draft", tenancy.RoleUser)
			recorder := serveWithRequestID(handler, request)
			assertErrorEnvelope(t, recorder, test.status, test.code, "request-platform-1")
		})
	}
}

func TestPlatformDraftRejectsInvalidJSON(t *testing.T) {
	service := &fakeAgentService{}
	handler := New(service, "")
	request := authenticatedRequest(http.MethodPut, "/platform/system-agents/agent-builder/draft", tenancy.RolePlatformAdmin)
	request.Body = io.NopCloser(strings.NewReader("{invalid"))
	recorder := serveWithRequestID(http.HandlerFunc(handler.ServePlatformHTTP), request)
	assertErrorEnvelope(t, recorder, http.StatusBadRequest, httpapi.CodeInvalidRequest, "request-platform-1")
}

func authenticatedRequest(method, path, role string) *http.Request {
	request := httptest.NewRequest(method, path, nil)
	request.Header.Set(httpapi.RequestIDHeader, "request-platform-1")
	organizationID := "org-a"
	if role == tenancy.RolePlatformAdmin {
		organizationID = ""
	}
	ctx := auth.ContextWithUser(request.Context(), &auth.UserContext{
		UserID: "actor", OrganizationID: organizationID, Role: role,
	})
	return request.WithContext(ctx)
}

func serveWithRequestID(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	httpapi.RequestIDMiddleware(handler).ServeHTTP(recorder, request)
	return recorder
}

func assertErrorEnvelope(
	t *testing.T,
	recorder *httptest.ResponseRecorder,
	status int,
	code string,
	requestID string,
) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, status, recorder.Body)
	}
	var response httpapi.ErrorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if response.Error.Code != code || response.Error.RequestID != requestID {
		t.Fatalf("error = %+v, want code=%q request_id=%q", response.Error, code, requestID)
	}
}
