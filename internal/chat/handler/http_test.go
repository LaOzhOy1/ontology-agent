package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	chatdto "ontofly/internal/chat/dto"
	chatservice "ontofly/internal/chat/service"
	"ontofly/internal/httpapi"
	"ontofly/internal/quota"
	"ontofly/internal/tenancy"
)

type fakeChatService struct {
	sendEvents []chatdto.StreamEvent
	sendErr    error
	getErr     error
}

func (s *fakeChatService) Create(context.Context, chatdto.CreateChatRequest) (*chatdto.Chat, error) {
	return &chatdto.Chat{ChatID: "chat-1"}, nil
}
func (s *fakeChatService) Get(context.Context, string) (*chatdto.Chat, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return &chatdto.Chat{ChatID: "chat-1"}, nil
}
func (s *fakeChatService) List(context.Context, string, string, int) (chatdto.ChatPage, error) {
	return chatdto.ChatPage{}, nil
}
func (s *fakeChatService) ListMessages(context.Context, string, string, int) (chatdto.MessagePage, error) {
	return chatdto.MessagePage{}, nil
}
func (s *fakeChatService) Archive(context.Context, string) error {
	return nil
}
func (s *fakeChatService) SendMessage(context.Context, string, chatdto.SendMessageRequest) (<-chan chatdto.StreamEvent, error) {
	if s.sendErr != nil {
		return nil, s.sendErr
	}
	events := make(chan chatdto.StreamEvent, len(s.sendEvents))
	for _, event := range s.sendEvents {
		events <- event
	}
	close(events)
	return events, nil
}
func (s *fakeChatService) ResumeRun(context.Context, string, string, chatdto.ResumeRunRequest) (<-chan chatdto.StreamEvent, error) {
	return s.SendMessage(context.Background(), "", chatdto.SendMessageRequest{})
}

func TestSendMessageSSEStartsWithPersistedIdentifiers(t *testing.T) {
	service := &fakeChatService{sendEvents: []chatdto.StreamEvent{{
		Type: "run_started", RunID: "run-1", MessageID: "message-1", ConversationID: "chat-1",
	}}}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	request := httptest.NewRequest(http.MethodPost, "/chats/chat-1/messages", strings.NewReader(
		`{"content":"hello","client_request_id":"request-1"}`,
	))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status=%d headers=%#v body=%s", response.Code, response.Header(), response.Body.String())
	}
	body := response.Body.String()
	if !strings.HasPrefix(body, "event: run_started\n") ||
		!strings.Contains(body, `"run_id":"run-1"`) ||
		!strings.Contains(body, `"message_id":"message-1"`) ||
		!strings.Contains(body, `"conversation_id":"chat-1"`) {
		t.Fatalf("body = %q", body)
	}
}

func TestResumeRouteStreamsExistingRun(t *testing.T) {
	service := &fakeChatService{sendEvents: []chatdto.StreamEvent{{
		Type: "run_resumed", RunID: "run-1", MessageID: "message-1", ConversationID: "chat-1",
	}}}
	handler := httpapi.RequestIDMiddleware(New(service, ""))
	request := httptest.NewRequest(
		http.MethodPost,
		"/chats/chat-1/runs/run-1/resume",
		strings.NewReader(`{"human_input":"approve"}`),
	)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "event: run_resumed\n") {
		t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestStableChatErrors(t *testing.T) {
	tests := []struct {
		name    string
		service *fakeChatService
		method  string
		path    string
		body    string
		status  int
		code    string
	}{
		{
			name: "active Run", service: &fakeChatService{sendErr: chatservice.ErrActiveRun},
			method: http.MethodPost, path: "/chats/chat-1/messages",
			body:   `{"content":"hello","client_request_id":"request-2"}`,
			status: http.StatusConflict, code: "active_run_exists",
		},
		{
			name: "hidden Chat", service: &fakeChatService{getErr: tenancy.ErrNotFound},
			method: http.MethodGet, path: "/chats/chat-other",
			status: http.StatusNotFound, code: httpapi.CodeNotFound,
		},
		{
			name: "invalid body", service: &fakeChatService{},
			method: http.MethodPost, path: "/chats",
			body:   `{"agent_id":"a","unknown":true}`,
			status: http.StatusBadRequest, code: httpapi.CodeInvalidRequest,
		},
		{
			name: "quota", service: &fakeChatService{sendErr: quota.TooMany("daily_runs", 10, 10)},
			method: http.MethodPost, path: "/chats/chat-1/messages",
			body:   `{"content":"hello","client_request_id":"request-3"}`,
			status: http.StatusTooManyRequests, code: httpapi.CodeQuotaExceeded,
		},
		{
			name: "payload", service: &fakeChatService{sendErr: quota.TooLarge("message_bytes", 11, 10)},
			method: http.MethodPost, path: "/chats/chat-1/messages",
			body:   `{"content":"hello","client_request_id":"request-4"}`,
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

func TestAPIKeyAndMethodChecks(t *testing.T) {
	handler := httpapi.RequestIDMiddleware(New(&fakeChatService{}, "secret"))
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/chats", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}

	request := httptest.NewRequest(http.MethodPut, "/chats/chat-1", nil)
	request.Header.Set("X-API-Key", "secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") == "" {
		t.Fatalf("status=%d allow=%q", response.Code, response.Header().Get("Allow"))
	}
}
