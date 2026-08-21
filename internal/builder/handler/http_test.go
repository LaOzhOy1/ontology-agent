package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	builderdto "ontofly/internal/builder/dto"
	builderrepo "ontofly/internal/builder/repo"
	"ontofly/internal/httpapi"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
)

type fakeBuilderService struct {
	events     []builderdto.StreamEvent
	sendErr    error
	getErr     error
	resumeSeen bool
}

func (s *fakeBuilderService) Create(context.Context, builderdto.CreateThreadRequest) (*builderdto.Thread, error) {
	return &builderdto.Thread{ThreadID: "thread-1"}, nil
}
func (s *fakeBuilderService) Get(context.Context, string) (*builderdto.Thread, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return &builderdto.Thread{ThreadID: "thread-1"}, nil
}
func (s *fakeBuilderService) List(context.Context, string, string, int) (builderdto.ThreadPage, error) {
	return builderdto.ThreadPage{}, nil
}
func (s *fakeBuilderService) ListTurns(context.Context, string, string, int) (builderdto.TurnPage, error) {
	return builderdto.TurnPage{}, nil
}
func (s *fakeBuilderService) Archive(context.Context, string) error {
	return nil
}
func (s *fakeBuilderService) SendMessage(context.Context, string, builderdto.SendMessageRequest) (<-chan builderdto.StreamEvent, error) {
	if s.sendErr != nil {
		return nil, s.sendErr
	}
	return stream(s.events), nil
}
func (s *fakeBuilderService) ResumeRun(context.Context, string, string, builderdto.ResumeRunRequest) (<-chan builderdto.StreamEvent, error) {
	s.resumeSeen = true
	if s.sendErr != nil {
		return nil, s.sendErr
	}
	return stream(s.events), nil
}

func TestSendMessageSSEStartsWithPersistedIdentifiers(t *testing.T) {
	service := &fakeBuilderService{events: []builderdto.StreamEvent{{
		Type: "run_started", RunID: "run-1", MessageID: "turn-1", ConversationID: "thread-1",
	}}}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	request := httptest.NewRequest(http.MethodPost, "/builder/threads/thread-1/messages", strings.NewReader(
		`{"content":"build it","client_request_id":"request-1"}`,
	))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status=%d headers=%#v body=%s", response.Code, response.Header(), response.Body.String())
	}
	body := response.Body.String()
	if !strings.HasPrefix(body, "event: run_started\n") ||
		!strings.Contains(body, `"run_id":"run-1"`) ||
		!strings.Contains(body, `"message_id":"turn-1"`) ||
		!strings.Contains(body, `"conversation_id":"thread-1"`) {
		t.Fatalf("body = %q", body)
	}
}

func TestResumeRouteStreamsExistingRun(t *testing.T) {
	service := &fakeBuilderService{events: []builderdto.StreamEvent{{
		Type: "run_resumed", RunID: "run-1", MessageID: "turn-1", ConversationID: "thread-1",
	}}}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	request := httptest.NewRequest(
		http.MethodPost,
		"/builder/threads/thread-1/runs/run-1/resume",
		strings.NewReader(`{"human_input":"approve"}`),
	)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !service.resumeSeen ||
		!strings.Contains(response.Body.String(), "event: run_resumed\n") {
		t.Fatalf("status=%d resume=%t body=%q", response.Code, service.resumeSeen, response.Body.String())
	}
}

func TestStableBuilderErrors(t *testing.T) {
	tests := []struct {
		name    string
		service *fakeBuilderService
		method  string
		path    string
		body    string
		status  int
		code    string
	}{
		{
			name: "active Run", service: &fakeBuilderService{sendErr: builderrepo.ErrActiveRun},
			method: http.MethodPost, path: "/builder/threads/thread-1/messages",
			body:   `{"content":"build it","client_request_id":"request-2"}`,
			status: http.StatusConflict, code: "active_run_exists",
		},
		{
			name: "archived Thread", service: &fakeBuilderService{sendErr: builderrepo.ErrArchivedThread},
			method: http.MethodPost, path: "/builder/threads/thread-1/messages",
			body:   `{"content":"build it","client_request_id":"request-2"}`,
			status: http.StatusConflict, code: "archived_conversation",
		},
		{
			name: "hidden Thread", service: &fakeBuilderService{getErr: tenancy.ErrNotFound},
			method: http.MethodGet, path: "/builder/threads/thread-other",
			status: http.StatusNotFound, code: httpapi.CodeNotFound,
		},
		{
			name: "unknown field", service: &fakeBuilderService{},
			method: http.MethodPost, path: "/builder/threads",
			body:   `{"title":"demo","unknown":true}`,
			status: http.StatusBadRequest, code: httpapi.CodeInvalidRequest,
		},
		{
			name: "trailing json", service: &fakeBuilderService{},
			method: http.MethodPost, path: "/builder/threads",
			body:   `{"title":"demo"} {}`,
			status: http.StatusBadRequest, code: httpapi.CodeInvalidRequest,
		},
		{
			name: "quota", service: &fakeBuilderService{sendErr: quota.TooMany("daily_runs", 10, 10)},
			method: http.MethodPost, path: "/builder/threads/thread-1/messages",
			body:   `{"content":"build it","client_request_id":"request-3"}`,
			status: http.StatusTooManyRequests, code: httpapi.CodeQuotaExceeded,
		},
		{
			name: "payload", service: &fakeBuilderService{sendErr: quota.TooLarge("message_bytes", 11, 10)},
			method: http.MethodPost, path: "/builder/threads/thread-1/messages",
			body:   `{"content":"build it","client_request_id":"request-4"}`,
			status: http.StatusRequestEntityTooLarge, code: httpapi.CodePayloadTooLarge,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := httpapi.RequestIDMiddleware(New(test.service, ""))
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			request.Header.Set(httpapi.RequestIDHeader, "request-test-123")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			var payload httpapi.ErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Error.Code != test.code || payload.Error.RequestID != "request-test-123" {
				t.Fatalf("error = %#v", payload.Error)
			}
		})
	}
}

func TestAPIKeyMethodAndPathChecks(t *testing.T) {
	handler := httpapi.RequestIDMiddleware(New(&fakeBuilderService{}, "secret"))
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/builder/threads", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}

	request := httptest.NewRequest(http.MethodPut, "/builder/threads/thread-1", nil)
	request.Header.Set("X-API-Key", "secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") == "" {
		t.Fatalf("status=%d allow=%q", response.Code, response.Header().Get("Allow"))
	}

	missing := httptest.NewRecorder()
	missingRequest := httptest.NewRequest(http.MethodGet, "/builder/threads/thread-1/unknown", nil)
	missingRequest.Header.Set("X-API-Key", "secret")
	handler.ServeHTTP(missing, missingRequest)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d", missing.Code)
	}
}

func stream(events []builderdto.StreamEvent) <-chan builderdto.StreamEvent {
	result := make(chan builderdto.StreamEvent, len(events))
	for _, event := range events {
		result <- event
	}
	close(result)
	return result
}
