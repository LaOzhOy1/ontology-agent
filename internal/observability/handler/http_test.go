package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/httpapi"
	"ontofly/internal/observability/dto"
	"ontofly/internal/tenancy"
)

func TestHandlerListsRunsAndReturnsDetail(t *testing.T) {
	service := &recordingTraceService{
		list:   dto.RunList{Runs: []dto.RunSummary{{RunID: "run-a", Status: "completed"}}, Total: 1, Page: 1, PageSize: 20},
		detail: &dto.RunDetail{Run: dto.RunSummary{RunID: "run-a", Status: "completed"}},
	}
	handler := New(service, "secret")

	request := httptest.NewRequest(http.MethodGet, "/logs/runs?agent_id=agent-a&status=completed&page=1", nil)
	request.Header.Set("X-API-Key", "secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", response.Code, response.Body.String())
	}
	if service.query.AgentID != "agent-a" || service.query.Status != "completed" || service.query.Page != 1 {
		t.Fatalf("parsed query = %#v", service.query)
	}
	var list dto.RunList
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || list.Total != 1 {
		t.Fatalf("list response = %#v, error = %v", list, err)
	}

	detailRequest := httptest.NewRequest(http.MethodGet, "/logs/runs/run-a", nil)
	detailRequest.Header.Set("X-API-Key", "secret")
	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, detailRequest)
	if detailResponse.Code != http.StatusOK || service.detailRunID != "run-a" {
		t.Fatalf("detail status = %d, run_id = %q", detailResponse.Code, service.detailRunID)
	}
}

func TestHandlerRejectsInvalidRunQuery(t *testing.T) {
	handler := httpapi.RequestIDMiddleware(New(&recordingTraceService{}, ""))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/logs/runs?page=zero", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	var payload httpapi.ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if payload.Error.Code != httpapi.CodeInvalidRequest || payload.Error.RequestID == "" {
		t.Fatalf("error payload = %+v", payload)
	}
}

func TestHandlerForwardsOrganizationAndMapsForbidden(t *testing.T) {
	service := &recordingTraceService{err: tenancy.ErrForbidden}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(
		http.MethodGet, "/logs/runs/run-a?organization_id=org-a", nil,
	))
	if response.Code != http.StatusForbidden || service.organizationID != "org-a" {
		t.Fatalf("status = %d organization_id = %q", response.Code, service.organizationID)
	}
	var payload httpapi.ErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if payload.Error.Code != httpapi.CodeForbidden {
		t.Fatalf("error payload = %+v", payload)
	}
}

type recordingTraceService struct {
	query          dto.RunQuery
	list           dto.RunList
	detail         *dto.RunDetail
	detailRunID    string
	organizationID string
	err            error
}

func (s *recordingTraceService) ListTrace(_ context.Context, _ string, organizationID string) ([]dto.TraceEvent, error) {
	s.organizationID = organizationID
	return nil, s.err
}

func (s *recordingTraceService) ListRuns(_ context.Context, query dto.RunQuery) (dto.RunList, error) {
	s.query = query
	s.organizationID = query.OrganizationID
	return s.list, s.err
}

func (s *recordingTraceService) GetRun(_ context.Context, runID, organizationID string) (*dto.RunDetail, error) {
	s.detailRunID = runID
	s.organizationID = organizationID
	return s.detail, s.err
}
