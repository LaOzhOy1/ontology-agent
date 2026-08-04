package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ontofly/internal/observability/dto"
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
	handler := New(&recordingTraceService{}, "")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/logs/runs?page=zero", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

type recordingTraceService struct {
	query       dto.RunQuery
	list        dto.RunList
	detail      *dto.RunDetail
	detailRunID string
}

func (s *recordingTraceService) ListTrace(context.Context, string) ([]dto.TraceEvent, error) {
	return nil, nil
}

func (s *recordingTraceService) ListRuns(_ context.Context, query dto.RunQuery) (dto.RunList, error) {
	s.query = query
	return s.list, nil
}

func (s *recordingTraceService) GetRun(_ context.Context, runID string) (*dto.RunDetail, error) {
	s.detailRunID = runID
	return s.detail, nil
}
