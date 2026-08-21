package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"ontofly/internal/auth"
	chatdto "ontofly/internal/chat/dto"
	"ontofly/internal/chat/model"
	observabilitymodel "ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
	workflowdto "ontofly/internal/workflow/dto"
)

type fakeRepository struct {
	prepared       model.PreparedRun
	chats          []model.Chat
	messages       []model.Message
	markedRunning  bool
	waiting        bool
	completed      *model.RunResult
	receivedCursor *model.ChatCursor
	receivedBefore *model.MessageCursor
	completeSignal chan struct{}
	renewErr       error
}

func (r *fakeRepository) Create(context.Context, tenancy.AccessScope, string, string) (*model.Chat, error) {
	chat := r.prepared.Chat
	return &chat, nil
}
func (r *fakeRepository) Get(context.Context, tenancy.AccessScope, string) (*model.Chat, error) {
	chat := r.prepared.Chat
	return &chat, nil
}
func (r *fakeRepository) List(_ context.Context, _ tenancy.AccessScope, _ string, cursor *model.ChatCursor, _ int) ([]model.Chat, error) {
	r.receivedCursor = cursor
	return r.chats, nil
}
func (r *fakeRepository) ListMessages(_ context.Context, _ tenancy.AccessScope, _ string, before *model.MessageCursor, _ int) ([]model.Message, error) {
	r.receivedBefore = before
	return r.messages, nil
}
func (r *fakeRepository) Archive(context.Context, tenancy.AccessScope, string) error {
	return nil
}
func (r *fakeRepository) PrepareMessage(context.Context, tenancy.AccessScope, string, string, string) (*model.PreparedRun, error) {
	result := r.prepared
	return &result, nil
}
func (r *fakeRepository) PrepareResume(context.Context, tenancy.AccessScope, string, string, string, time.Time) (*model.PreparedRun, error) {
	result := r.prepared
	result.Run.Status = model.RunStatusRunning
	return &result, nil
}
func (r *fakeRepository) MarkRunRunning(context.Context, tenancy.AccessScope, string, string, string, time.Time) error {
	r.markedRunning = true
	return nil
}
func (r *fakeRepository) RenewRunLease(context.Context, tenancy.AccessScope, string, string, string, time.Time) error {
	return r.renewErr
}
func (r *fakeRepository) MarkRunWaitingHuman(context.Context, tenancy.AccessScope, string, string, string, string, []byte) error {
	r.waiting = true
	return nil
}
func (r *fakeRepository) CompleteRun(_ context.Context, _ tenancy.AccessScope, _, _, _ string, result model.RunResult) error {
	r.completed = &result
	if r.completeSignal != nil {
		close(r.completeSignal)
		r.completeSignal = nil
	}
	return nil
}

type fakeWorkflow struct {
	events []observabilitymodel.Event
	err    error
	calls  int
	block  bool
}

func (w *fakeWorkflow) RunPinned(
	ctx context.Context,
	_ string,
	_ string,
	_ uint64,
	_ workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	w.calls++
	if w.err != nil {
		return nil, w.err
	}
	if w.block {
		events := make(chan observabilitymodel.Event)
		go func() {
			<-ctx.Done()
			close(events)
		}()
		return events, nil
	}
	events := make(chan observabilitymodel.Event, len(w.events))
	for _, event := range w.events {
		events <- event
	}
	close(events)
	return events, nil
}

func (w *fakeWorkflow) Resume(
	_ context.Context,
	_ string,
	_ workflowdto.ResumeRequest,
) (<-chan observabilitymodel.Event, error) {
	return w.RunPinned(context.Background(), "", "", 0, workflowdto.RunRequest{})
}

func TestSendMessageCompletesFromEndOutput(t *testing.T) {
	repository := &fakeRepository{prepared: preparedRun()}
	workflow := &fakeWorkflow{events: []observabilitymodel.Event{
		{Type: "text_delta", RunID: "engine-run", Status: observabilitymodel.EventStatusStreaming, Delta: "partial"},
		{Type: "think_delta", RunID: "engine-run", Status: observabilitymodel.EventStatusStreaming, Delta: "reason"},
		{RunID: "engine-run", NodeType: "end", Status: observabilitymodel.EventStatusCompleted, Output: map[string]any{"answer": "final"}},
	}}
	service := New(repository, workflow)
	events, err := service.SendMessage(userContext(), "chat-1", chatdto.SendMessageRequest{
		Content: "hello", ClientRequestID: "request-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	collected := collect(events)
	if len(collected) < 3 || collected[0].Type != "run_started" || collected[0].RunID != "run-1" {
		t.Fatalf("events = %#v", collected)
	}
	last := collected[len(collected)-1]
	if last.Type != "run_completed" || last.Content != "final" {
		t.Fatalf("terminal event = %#v", last)
	}
	if !repository.markedRunning || repository.completed == nil ||
		repository.completed.Status != model.RunStatusCompleted ||
		repository.completed.Content != "final" ||
		string(repository.completed.Metadata) != `{"think":"reason"}` {
		t.Fatalf("repository result = %#v", repository.completed)
	}
	workflowEvent, ok := collected[1].WorkflowEvent.(observabilitymodel.Event)
	if !ok || workflowEvent.RunID != "engine-run" || collected[1].RunID != "run-1" {
		t.Fatalf("workflow event did not preserve Run ID boundary: %#v", collected[1])
	}
}

func TestSendMessageFailureAndWaitingHuman(t *testing.T) {
	tests := []struct {
		name       string
		events     []observabilitymodel.Event
		wantType   string
		wantStatus string
	}{
		{
			name: "failed",
			events: []observabilitymodel.Event{{
				NodeType: "agent", Status: observabilitymodel.EventStatusFailed, Error: "model unavailable",
			}},
			wantType: "run_failed", wantStatus: model.RunStatusFailed,
		},
		{
			name: "waiting",
			events: []observabilitymodel.Event{{
				NodeType: "agent", Status: observabilitymodel.EventStatusWaitingHuman,
				Output: map[string]any{"human_prompt": "approve?"},
			}},
			wantType: "run_waiting_human", wantStatus: model.RunStatusWaitingHuman,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repository := &fakeRepository{prepared: preparedRun()}
			service := New(repository, &fakeWorkflow{events: test.events})
			events, err := service.SendMessage(userContext(), "chat-1", chatdto.SendMessageRequest{
				Content: "hello", ClientRequestID: "request-1",
			})
			if err != nil {
				t.Fatal(err)
			}
			collected := collect(events)
			last := collected[len(collected)-1]
			if last.Type != test.wantType || last.Status != test.wantStatus {
				t.Fatalf("terminal event = %#v", last)
			}
			if test.wantStatus == model.RunStatusWaitingHuman {
				if !repository.waiting || repository.completed != nil {
					t.Fatalf("waiting transition: waiting=%t completed=%#v", repository.waiting, repository.completed)
				}
			} else if repository.completed == nil || repository.completed.Status != test.wantStatus {
				t.Fatalf("completed = %#v", repository.completed)
			}
		})
	}
}

func TestIdempotentMessageDoesNotRestartWorkflow(t *testing.T) {
	prepared := preparedRun()
	prepared.Idempotent = true
	prepared.Run.Status = model.RunStatusCompleted
	prepared.AssistantMessage.Content = "stored"
	repository := &fakeRepository{prepared: prepared}
	workflow := &fakeWorkflow{}
	service := New(repository, workflow)
	events, err := service.SendMessage(userContext(), "chat-1", chatdto.SendMessageRequest{
		Content: "hello", ClientRequestID: "request-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	collected := collect(events)
	if workflow.calls != 0 || len(collected) != 2 ||
		collected[1].Type != "run_completed" || collected[1].Content != "stored" {
		t.Fatalf("calls=%d events=%#v", workflow.calls, collected)
	}
}

func TestResumeRunContinuesExistingRun(t *testing.T) {
	prepared := preparedRun()
	prepared.Run.Status = model.RunStatusWaitingHuman
	repository := &fakeRepository{prepared: prepared}
	workflow := &fakeWorkflow{events: []observabilitymodel.Event{{
		RunID: "run-1", NodeType: "end",
		Status: observabilitymodel.EventStatusCompleted,
		Output: map[string]any{"answer": "approved"},
	}}}
	service := New(repository, workflow)
	events, err := service.ResumeRun(userContext(), "chat-1", "run-1", chatdto.ResumeRunRequest{
		HumanInput: "yes",
	})
	if err != nil {
		t.Fatal(err)
	}
	collected := collect(events)
	if collected[0].Type != "run_resumed" || collected[len(collected)-1].Type != "run_completed" {
		t.Fatalf("events = %#v", collected)
	}
	if repository.completed == nil || repository.completed.Content != "approved" {
		t.Fatalf("completed = %#v", repository.completed)
	}
}

func TestHeartbeatFailureInterruptsRun(t *testing.T) {
	repository := &fakeRepository{
		prepared: preparedRun(), renewErr: tenancy.ErrConflict,
	}
	service := New(repository, &fakeWorkflow{block: true})
	service.heartbeatInterval = time.Millisecond
	service.leaseDuration = 10 * time.Millisecond
	events, err := service.SendMessage(userContext(), "chat-1", chatdto.SendMessageRequest{
		Content: "hello", ClientRequestID: "request-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	collected := collect(events)
	last := collected[len(collected)-1]
	if last.Type != "run_interrupted" || repository.completed == nil ||
		repository.completed.Status != model.RunStatusInterrupted {
		t.Fatalf("events=%#v completed=%#v", collected, repository.completed)
	}
}

func TestCursorPagesRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	repository := &fakeRepository{
		prepared: preparedRun(),
		chats: []model.Chat{
			{ID: 3, ChatID: "chat-3", UpdatedAt: now},
			{ID: 2, ChatID: "chat-2", UpdatedAt: now.Add(-time.Second)},
		},
		messages: []model.Message{
			{ID: 3, MessageUID: "message-3", CreatedAt: now},
			{ID: 2, MessageUID: "message-2", CreatedAt: now.Add(-time.Second)},
		},
	}
	service := New(repository, &fakeWorkflow{})
	chatPage, err := service.List(userContext(), "", "", 1)
	if err != nil || chatPage.NextCursor == "" {
		t.Fatalf("Chat page = %#v, error = %v", chatPage, err)
	}
	if _, err := service.List(userContext(), "", chatPage.NextCursor, 1); err != nil {
		t.Fatal(err)
	}
	if repository.receivedCursor == nil || repository.receivedCursor.ID != 3 {
		t.Fatalf("Chat cursor = %#v", repository.receivedCursor)
	}
	messagePage, err := service.ListMessages(userContext(), "chat-1", "", 1)
	if err != nil || messagePage.NextBefore == "" {
		t.Fatalf("message page = %#v, error = %v", messagePage, err)
	}
	if _, err := service.ListMessages(userContext(), "chat-1", messagePage.NextBefore, 1); err != nil {
		t.Fatal(err)
	}
	if repository.receivedBefore == nil || repository.receivedBefore.ID != 3 {
		t.Fatalf("message cursor = %#v", repository.receivedBefore)
	}
}

func TestPlatformAdminCannotUsePersonalChats(t *testing.T) {
	ctx := auth.ContextWithUser(context.Background(), &auth.UserContext{
		UserID: "platform", Role: tenancy.RolePlatformAdmin,
	})
	_, err := New(&fakeRepository{}, &fakeWorkflow{}).Get(ctx, "chat-1")
	if !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("error = %v", err)
	}
}

func preparedRun() model.PreparedRun {
	return model.PreparedRun{
		Chat: model.Chat{ChatID: "chat-1", OrganizationID: "org-1", UserID: "user-1", AgentUID: "agent-uid"},
		Run: model.Run{
			RunID: "run-1", ConversationID: "chat-1", OrganizationID: "org-1",
			UserID: "user-1", AgentUID: "agent-uid", Status: model.RunStatusQueued, SessionID: "session-1",
			DefinitionRecordID: 42,
		},
		UserMessage: model.Message{
			MessageUID: "message-user", ChatID: "chat-1", RunID: "run-1", Content: "hello",
		},
		AssistantMessage: model.Message{
			MessageUID: "message-assistant", ChatID: "chat-1", RunID: "run-1", Status: "streaming",
		},
	}
}

func userContext() context.Context {
	return auth.ContextWithUser(context.Background(), &auth.UserContext{
		UserID: "user-1", OrganizationID: "org-1", Role: tenancy.RoleUser,
	})
}

func collect(events <-chan chatdto.StreamEvent) []chatdto.StreamEvent {
	var result []chatdto.StreamEvent
	for event := range events {
		result = append(result, event)
	}
	return result
}
