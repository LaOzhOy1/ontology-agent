package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"ontofly/internal/auth"
	builderdto "ontofly/internal/builder/dto"
	buildermodel "ontofly/internal/builder/model"
	chatmodel "ontofly/internal/chat/model"
	observabilitymodel "ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
	workflowdto "ontofly/internal/workflow/dto"
)

type fakeRepository struct {
	prepared       buildermodel.PreparedRun
	threads        []buildermodel.Thread
	turns          []buildermodel.Turn
	markedRunning  bool
	waiting        bool
	completed      *chatmodel.RunResult
	receivedCursor *buildermodel.ThreadCursor
	receivedBefore *buildermodel.TurnCursor
	renewErr       error
}

func (r *fakeRepository) Create(context.Context, tenancy.AccessScope, string, string) (*buildermodel.Thread, error) {
	thread := r.prepared.Thread
	return &thread, nil
}
func (r *fakeRepository) Get(context.Context, tenancy.AccessScope, string) (*buildermodel.Thread, error) {
	thread := r.prepared.Thread
	return &thread, nil
}
func (r *fakeRepository) List(_ context.Context, _ tenancy.AccessScope, _ string, cursor *buildermodel.ThreadCursor, _ int) ([]buildermodel.Thread, error) {
	r.receivedCursor = cursor
	return r.threads, nil
}
func (r *fakeRepository) ListTurns(_ context.Context, _ tenancy.AccessScope, _ string, before *buildermodel.TurnCursor, _ int) ([]buildermodel.Turn, error) {
	r.receivedBefore = before
	return r.turns, nil
}
func (r *fakeRepository) Archive(context.Context, tenancy.AccessScope, string) error {
	return nil
}
func (r *fakeRepository) PrepareTurn(context.Context, tenancy.AccessScope, string, string, string) (*buildermodel.PreparedRun, error) {
	result := r.prepared
	return &result, nil
}
func (r *fakeRepository) PrepareResume(context.Context, tenancy.AccessScope, string, string, string, time.Time) (*buildermodel.PreparedRun, error) {
	result := r.prepared
	result.Run.Status = chatmodel.RunStatusRunning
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
func (r *fakeRepository) CompleteRun(_ context.Context, _ tenancy.AccessScope, _, _, _ string, result chatmodel.RunResult) error {
	r.completed = &result
	return nil
}

type fakeWorkflow struct {
	events      []observabilitymodel.Event
	err         error
	calls       int
	block       bool
	lastAgent   string
	lastRecord  uint64
	lastRequest workflowdto.RunRequest
}

func (w *fakeWorkflow) RunPinned(
	ctx context.Context,
	_ string,
	agentUID string,
	recordID uint64,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	w.calls++
	w.lastAgent = agentUID
	w.lastRecord = recordID
	w.lastRequest = request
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
	ctx context.Context,
	_ string,
	_ workflowdto.ResumeRequest,
) (<-chan observabilitymodel.Event, error) {
	return w.RunPinned(ctx, "", "", 0, workflowdto.RunRequest{})
}

func TestSendMessageCompletesFromEndOutput(t *testing.T) {
	repository := &fakeRepository{prepared: preparedRun()}
	workflow := &fakeWorkflow{events: []observabilitymodel.Event{
		{Type: "text_delta", Status: observabilitymodel.EventStatusStreaming, Delta: "partial"},
		{Type: "think_delta", Status: observabilitymodel.EventStatusStreaming, Delta: "reason"},
		{NodeType: "end", Status: observabilitymodel.EventStatusCompleted, Output: map[string]any{"answer": "final"}},
	}}
	service := New(repository, workflow)
	events, err := service.SendMessage(userContext(), "thread-1", builderdto.SendMessageRequest{
		Content: "build it", ClientRequestID: "request-1", OntologyID: "ontology-1",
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
		repository.completed.Status != chatmodel.RunStatusCompleted ||
		repository.completed.Content != "final" ||
		string(repository.completed.Metadata) != `{"think":"reason"}` {
		t.Fatalf("repository result = %#v", repository.completed)
	}
	input, ok := workflow.lastRequest.Input.(map[string]any)
	if !ok ||
		workflow.lastAgent != "builder-agent-uid" || workflow.lastRecord != 42 ||
		input["request"] != "build it" ||
		input["ontology_id"] != "ontology-1" ||
		input["target_agent_id"] != "target-agent-uid" {
		t.Fatalf("pinned workflow request = %#v", workflow)
	}
}

func TestNewAgentNameIsExecutionContextNotPersistedContent(t *testing.T) {
	prepared := preparedRun()
	prepared.Thread.TargetAgentUID = ""
	prepared.Thread.Title = "new-agent"
	repository := &fakeRepository{prepared: prepared}
	workflow := &fakeWorkflow{events: []observabilitymodel.Event{{
		NodeType: "end", Status: observabilitymodel.EventStatusCompleted,
		Output: map[string]any{"answer": "done"},
	}}}
	events, err := New(repository, workflow).SendMessage(
		userContext(), "thread-1",
		builderdto.SendMessageRequest{Content: "build it", ClientRequestID: "request-1"},
	)
	if err != nil {
		t.Fatal(err)
	}
	_ = collect(events)
	input, ok := workflow.lastRequest.Input.(map[string]any)
	if !ok || input["request"] != "目标 Agent ID：new-agent\n\n用户需求：build it" {
		t.Fatalf("workflow input = %#v", workflow.lastRequest.Input)
	}
	if repository.prepared.UserTurn.Content != "build it" {
		t.Fatalf("persisted content = %q", repository.prepared.UserTurn.Content)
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
			wantType: "run_failed", wantStatus: chatmodel.RunStatusFailed,
		},
		{
			name: "waiting",
			events: []observabilitymodel.Event{{
				NodeType: "agent", Status: observabilitymodel.EventStatusWaitingHuman,
				Output: map[string]any{"human_prompt": "approve?"},
			}},
			wantType: "run_waiting_human", wantStatus: chatmodel.RunStatusWaitingHuman,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repository := &fakeRepository{prepared: preparedRun()}
			service := New(repository, &fakeWorkflow{events: test.events})
			events, err := service.SendMessage(userContext(), "thread-1", builderdto.SendMessageRequest{
				Content: "build it", ClientRequestID: "request-1",
			})
			if err != nil {
				t.Fatal(err)
			}
			collected := collect(events)
			last := collected[len(collected)-1]
			if last.Type != test.wantType || last.Status != test.wantStatus {
				t.Fatalf("terminal event = %#v", last)
			}
			if test.wantStatus == chatmodel.RunStatusWaitingHuman {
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
	prepared.Run.Status = chatmodel.RunStatusCompleted
	prepared.AssistantTurn.Content = "stored"
	repository := &fakeRepository{prepared: prepared}
	workflow := &fakeWorkflow{}
	events, err := New(repository, workflow).SendMessage(
		userContext(), "thread-1",
		builderdto.SendMessageRequest{Content: "build it", ClientRequestID: "request-1"},
	)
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
	prepared.Run.Status = chatmodel.RunStatusWaitingHuman
	repository := &fakeRepository{prepared: prepared}
	workflow := &fakeWorkflow{events: []observabilitymodel.Event{{
		NodeType: "end", Status: observabilitymodel.EventStatusCompleted,
		Output: map[string]any{"answer": "approved"},
	}}}
	events, err := New(repository, workflow).ResumeRun(
		userContext(), "thread-1", "run-1",
		builderdto.ResumeRunRequest{HumanInput: "yes"},
	)
	if err != nil {
		t.Fatal(err)
	}
	collected := collect(events)
	if collected[0].Type != "run_resumed" ||
		collected[len(collected)-1].Type != "run_completed" ||
		repository.completed == nil || repository.completed.Content != "approved" {
		t.Fatalf("events=%#v completed=%#v", collected, repository.completed)
	}
}

func TestHeartbeatFailureInterruptsRun(t *testing.T) {
	repository := &fakeRepository{prepared: preparedRun(), renewErr: tenancy.ErrConflict}
	service := New(repository, &fakeWorkflow{block: true})
	service.heartbeatInterval = time.Millisecond
	service.leaseDuration = 10 * time.Millisecond
	events, err := service.SendMessage(userContext(), "thread-1", builderdto.SendMessageRequest{
		Content: "build it", ClientRequestID: "request-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	collected := collect(events)
	last := collected[len(collected)-1]
	if last.Type != "run_interrupted" || repository.completed == nil ||
		repository.completed.Status != chatmodel.RunStatusInterrupted {
		t.Fatalf("events=%#v completed=%#v", collected, repository.completed)
	}
}

func TestCursorPagesRoundTrip(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	repository := &fakeRepository{
		prepared: preparedRun(),
		threads: []buildermodel.Thread{
			{ID: 3, ThreadID: "thread-3", UpdatedAt: now},
			{ID: 2, ThreadID: "thread-2", UpdatedAt: now.Add(-time.Second)},
		},
		turns: []buildermodel.Turn{
			{ID: 3, TurnUID: "turn-3", CreatedAt: now},
			{ID: 2, TurnUID: "turn-2", CreatedAt: now.Add(-time.Second)},
		},
	}
	service := New(repository, &fakeWorkflow{})
	threadPage, err := service.List(userContext(), "", "", 1)
	if err != nil || threadPage.NextCursor == "" {
		t.Fatalf("Thread page = %#v, error = %v", threadPage, err)
	}
	if _, err := service.List(userContext(), "", threadPage.NextCursor, 1); err != nil {
		t.Fatal(err)
	}
	if repository.receivedCursor == nil || repository.receivedCursor.ID != 3 {
		t.Fatalf("Thread cursor = %#v", repository.receivedCursor)
	}
	turnPage, err := service.ListTurns(userContext(), "thread-1", "", 1)
	if err != nil || turnPage.NextBefore == "" {
		t.Fatalf("Turn page = %#v, error = %v", turnPage, err)
	}
	if _, err := service.ListTurns(userContext(), "thread-1", turnPage.NextBefore, 1); err != nil {
		t.Fatal(err)
	}
	if repository.receivedBefore == nil || repository.receivedBefore.ID != 3 {
		t.Fatalf("Turn cursor = %#v", repository.receivedBefore)
	}
}

func TestPlatformAdminCannotUsePersonalBuilderThreads(t *testing.T) {
	ctx := auth.ContextWithUser(context.Background(), &auth.UserContext{
		UserID: "platform", Role: tenancy.RolePlatformAdmin,
	})
	_, err := New(&fakeRepository{}, &fakeWorkflow{}).Get(ctx, "thread-1")
	if !errors.Is(err, tenancy.ErrForbidden) {
		t.Fatalf("error = %v", err)
	}
}

func preparedRun() buildermodel.PreparedRun {
	return buildermodel.PreparedRun{
		Thread: buildermodel.Thread{
			ThreadID: "thread-1", OrganizationID: "org-1", UserID: "user-1",
			TargetAgentUID: "target-agent-uid",
		},
		Run: chatmodel.Run{
			RunID: "run-1", ConversationID: "thread-1",
			OrganizationID: "org-1", UserID: "user-1",
			AgentUID: "builder-agent-uid", Status: chatmodel.RunStatusQueued,
			SessionID: "session-1", DefinitionRecordID: 42,
		},
		UserTurn: buildermodel.Turn{
			TurnUID: "turn-user", ThreadID: "thread-1", RunID: "run-1", Content: "build it",
		},
		AssistantTurn: buildermodel.Turn{
			TurnUID: "turn-assistant", ThreadID: "thread-1", RunID: "run-1", Status: "streaming",
		},
	}
}

func userContext() context.Context {
	return auth.ContextWithUser(context.Background(), &auth.UserContext{
		UserID: "user-1", OrganizationID: "org-1", Role: tenancy.RoleUser,
	})
}

func collect(events <-chan builderdto.StreamEvent) []builderdto.StreamEvent {
	var result []builderdto.StreamEvent
	for event := range events {
		result = append(result, event)
	}
	return result
}
