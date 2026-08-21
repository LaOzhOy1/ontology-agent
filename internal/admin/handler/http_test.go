package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/admin/model"
	"ontofly/internal/httpapi"
	"ontofly/internal/tenancy"
)

func TestHandlerRoutesOrganizationResources(t *testing.T) {
	service := &recordingService{}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	for _, test := range []struct {
		path         string
		resourceType string
	}{
		{path: "/admin/organizations/org-a/agents?limit=10", resourceType: "agents"},
		{path: "/admin/organizations/org-a/chats", resourceType: tenancy.ConversationTypeChat},
		{path: "/admin/organizations/org-a/builder/threads", resourceType: tenancy.ConversationTypeBuilder},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d body = %s", test.path, response.Code, response.Body.String())
		}
		if service.organizationID != "org-a" || service.resourceType != test.resourceType {
			t.Fatalf("route = %q/%q", service.organizationID, service.resourceType)
		}
	}
}

func TestHandlerMapsHiddenOrganizationToStableNotFound(t *testing.T) {
	service := &recordingService{err: tenancy.ErrNotFound}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	request := httptest.NewRequest(http.MethodGet, "/admin/organizations/org-b/chats", nil)
	request.Header.Set(httpapi.RequestIDHeader, "admin-request-1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
	}
	var payload httpapi.ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Code != httpapi.CodeNotFound || payload.Error.RequestID != "admin-request-1" {
		t.Fatalf("payload = %+v", payload)
	}
}

type recordingService struct {
	organizationID string
	resourceType   string
	err            error
}

func (s *recordingService) ListAgents(
	_ context.Context, organizationID, _ string, _ int,
) (model.Page[model.Agent], error) {
	s.organizationID = organizationID
	s.resourceType = "agents"
	return model.Page[model.Agent]{}, s.err
}

func (s *recordingService) ListConversations(
	_ context.Context, organizationID, conversationType, _ string, _ int,
) (model.Page[model.Conversation], error) {
	s.organizationID = organizationID
	s.resourceType = conversationType
	return model.Page[model.Conversation]{}, s.err
}

func (s *recordingService) ListAuditEvents(
	_ context.Context, query model.Query, _ string,
) (model.Page[model.AuditEvent], error) {
	s.organizationID = query.OrganizationID
	s.resourceType = "audit"
	return model.Page[model.AuditEvent]{}, s.err
}
