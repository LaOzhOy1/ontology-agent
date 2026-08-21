// Package service coordinates durable Builder Threads and workflow runs.
package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	agentdsldto "ontofly/internal/agentdsl/dto"
	builderdto "ontofly/internal/builder/dto"
	buildermodel "ontofly/internal/builder/model"
	chatmodel "ontofly/internal/chat/model"
	observabilitymodel "ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
	workflowdto "ontofly/internal/workflow/dto"
)

const (
	defaultRunTimeout        = 30 * time.Minute
	defaultLeaseDuration     = 90 * time.Second
	defaultHeartbeatInterval = 30 * time.Second
)

var ErrInvalidRequest = errors.New("invalid request")

type Repository interface {
	Create(context.Context, tenancy.AccessScope, string, string) (*buildermodel.Thread, error)
	Get(context.Context, tenancy.AccessScope, string) (*buildermodel.Thread, error)
	List(context.Context, tenancy.AccessScope, string, *buildermodel.ThreadCursor, int) ([]buildermodel.Thread, error)
	ListTurns(context.Context, tenancy.AccessScope, string, *buildermodel.TurnCursor, int) ([]buildermodel.Turn, error)
	Archive(context.Context, tenancy.AccessScope, string) error
	PrepareTurn(context.Context, tenancy.AccessScope, string, string, string) (*buildermodel.PreparedRun, error)
	PrepareResume(context.Context, tenancy.AccessScope, string, string, string, time.Time) (*buildermodel.PreparedRun, error)
	MarkRunRunning(context.Context, tenancy.AccessScope, string, string, string, time.Time) error
	RenewRunLease(context.Context, tenancy.AccessScope, string, string, string, time.Time) error
	MarkRunWaitingHuman(context.Context, tenancy.AccessScope, string, string, string, string, []byte) error
	CompleteRun(context.Context, tenancy.AccessScope, string, string, string, chatmodel.RunResult) error
}

type WorkflowRunner interface {
	RunPinned(context.Context, string, string, uint64, workflowdto.RunRequest) (<-chan observabilitymodel.Event, error)
	Resume(context.Context, string, workflowdto.ResumeRequest) (<-chan observabilitymodel.Event, error)
}

type Service struct {
	repository        Repository
	workflow          WorkflowRunner
	runTimeout        time.Duration
	leaseOwner        string
	leaseDuration     time.Duration
	heartbeatInterval time.Duration
}

func New(repository Repository, workflow WorkflowRunner) *Service {
	return &Service{
		repository: repository, workflow: workflow,
		runTimeout: defaultRunTimeout, leaseOwner: newLeaseOwner(),
		leaseDuration: defaultLeaseDuration, heartbeatInterval: defaultHeartbeatInterval,
	}
}

func (s *Service) Create(ctx context.Context, request builderdto.CreateThreadRequest) (*builderdto.Thread, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := s.repository.Create(ctx, scope, request.TargetAgentID, request.Title)
	if err != nil {
		return nil, err
	}
	result := threadDTO(*thread)
	return &result, nil
}

func (s *Service) Get(ctx context.Context, threadID string) (*builderdto.Thread, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := s.repository.Get(ctx, scope, threadID)
	if err != nil {
		return nil, err
	}
	result := threadDTO(*thread)
	return &result, nil
}

func (s *Service) List(ctx context.Context, status, cursor string, limit int) (builderdto.ThreadPage, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return builderdto.ThreadPage{}, err
	}
	if status != "" && status != buildermodel.ThreadStatusActive && status != buildermodel.ThreadStatusArchived {
		return builderdto.ThreadPage{}, fmt.Errorf("%w: invalid status", ErrInvalidRequest)
	}
	limit = normalizeLimit(limit, 20)
	decoded, err := decodeThreadCursor(cursor)
	if err != nil {
		return builderdto.ThreadPage{}, err
	}
	threads, err := s.repository.List(ctx, scope, status, decoded, limit+1)
	if err != nil {
		return builderdto.ThreadPage{}, err
	}
	page := builderdto.ThreadPage{Threads: make([]builderdto.Thread, 0, min(limit, len(threads)))}
	for _, thread := range threads[:min(limit, len(threads))] {
		page.Threads = append(page.Threads, threadDTO(thread))
	}
	if len(threads) > limit {
		last := threads[limit-1]
		page.NextCursor = encodeCursor(last.UpdatedAt, last.ID)
	}
	return page, nil
}

func (s *Service) ListTurns(ctx context.Context, threadID, before string, limit int) (builderdto.TurnPage, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return builderdto.TurnPage{}, err
	}
	limit = normalizeLimit(limit, 50)
	decoded, err := decodeTurnCursor(before)
	if err != nil {
		return builderdto.TurnPage{}, err
	}
	turns, err := s.repository.ListTurns(ctx, scope, threadID, decoded, limit+1)
	if err != nil {
		return builderdto.TurnPage{}, err
	}
	page := builderdto.TurnPage{Turns: make([]builderdto.Turn, 0, min(limit, len(turns)))}
	for _, turn := range turns[:min(limit, len(turns))] {
		page.Turns = append(page.Turns, turnDTO(turn))
	}
	if len(turns) > limit {
		last := turns[limit-1]
		page.NextBefore = encodeCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}

func (s *Service) Archive(ctx context.Context, threadID string) error {
	scope, err := personalScope(ctx)
	if err != nil {
		return err
	}
	return s.repository.Archive(ctx, scope, threadID)
}

func (s *Service) SendMessage(
	requestCtx context.Context,
	threadID string,
	request builderdto.SendMessageRequest,
) (<-chan builderdto.StreamEvent, error) {
	scope, err := personalScope(requestCtx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.Content) == "" || strings.TrimSpace(request.ClientRequestID) == "" {
		return nil, fmt.Errorf("%w: content and client_request_id are required", ErrInvalidRequest)
	}
	prepared, err := s.repository.PrepareTurn(
		requestCtx, scope, threadID, request.Content, request.ClientRequestID,
	)
	if err != nil {
		return nil, err
	}
	stream := make(chan builderdto.StreamEvent, 32)
	stream <- streamEvent("run_started", *prepared)
	if prepared.Idempotent {
		stream <- idempotentEvent(*prepared)
		close(stream)
		return stream, nil
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(requestCtx), s.runTimeout)
	go func() {
		defer cancel()
		defer close(stream)
		s.execute(runCtx, requestCtx, scope, *prepared, request.OntologyID, stream)
	}()
	return stream, nil
}

func (s *Service) ResumeRun(
	requestCtx context.Context,
	threadID, runID string,
	request builderdto.ResumeRunRequest,
) (<-chan builderdto.StreamEvent, error) {
	scope, err := personalScope(requestCtx)
	if err != nil {
		return nil, err
	}
	prepared, err := s.repository.PrepareResume(
		requestCtx, scope, threadID, runID, s.leaseOwner, time.Now().UTC().Add(s.leaseDuration),
	)
	if err != nil {
		return nil, err
	}
	stream := make(chan builderdto.StreamEvent, 32)
	stream <- streamEvent("run_resumed", *prepared)
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(requestCtx), s.runTimeout)
	go func() {
		defer cancel()
		defer close(stream)
		runCtx = tenancy.ContextWithRunScope(runCtx, tenancy.RunScope{
			OrganizationID:   scope.OrganizationID,
			UserID:           scope.UserID,
			ConversationType: tenancy.ConversationTypeBuilder,
			ConversationID:   prepared.Thread.ThreadID,
			SessionID:        prepared.Run.SessionID,
			RunID:            prepared.Run.RunID,
			AgentUID:         prepared.Run.AgentUID,
		})
		stop := s.startHeartbeat(runCtx, cancel, scope, *prepared)
		defer stop()
		events, err := s.workflow.Resume(runCtx, runID, workflowdto.ResumeRequest{
			HumanInput: request.HumanInput, Option: request.Option,
		})
		if err != nil {
			s.failRun(runCtx, requestCtx, scope, *prepared, stream, "resume_failed", err)
			return
		}
		s.finishEvents(runCtx, requestCtx, scope, *prepared, events, stream)
	}()
	return stream, nil
}

func (s *Service) execute(
	runCtx, requestCtx context.Context,
	scope tenancy.AccessScope,
	prepared buildermodel.PreparedRun,
	ontologyID string,
	stream chan<- builderdto.StreamEvent,
) {
	if err := s.repository.MarkRunRunning(
		runCtx, scope, prepared.Thread.ThreadID, prepared.Run.RunID,
		s.leaseOwner, time.Now().UTC().Add(s.leaseDuration),
	); err != nil {
		s.failRun(runCtx, requestCtx, scope, prepared, stream, "run_start_failed", err)
		return
	}
	leaseCtx, cancel := context.WithCancel(runCtx)
	defer cancel()
	leaseCtx = tenancy.ContextWithRunScope(leaseCtx, tenancy.RunScope{
		OrganizationID:   scope.OrganizationID,
		UserID:           scope.UserID,
		ConversationType: tenancy.ConversationTypeBuilder,
		ConversationID:   prepared.Thread.ThreadID,
		SessionID:        prepared.Run.SessionID,
		RunID:            prepared.Run.RunID,
		AgentUID:         prepared.Run.AgentUID,
	})
	stop := s.startHeartbeat(leaseCtx, cancel, scope, prepared)
	defer stop()
	workflowRequest := prepared.UserTurn.Content
	if prepared.Thread.TargetAgentUID == "" && strings.TrimSpace(prepared.Thread.Title) != "" {
		workflowRequest = fmt.Sprintf(
			"目标 Agent ID：%s\n\n用户需求：%s",
			strings.TrimSpace(prepared.Thread.Title),
			prepared.UserTurn.Content,
		)
	}
	events, err := s.workflow.RunPinned(
		leaseCtx, prepared.Run.RunID, prepared.Run.AgentUID,
		prepared.Run.DefinitionRecordID, workflowdto.RunRequest{
			Input: map[string]any{
				"request":         workflowRequest,
				"ontology_id":     strings.TrimSpace(ontologyID),
				"target_agent_id": prepared.Thread.TargetAgentUID,
			},
			SessionID: prepared.Run.SessionID,
		},
	)
	if err != nil {
		s.failRun(leaseCtx, requestCtx, scope, prepared, stream, "workflow_start_failed", err)
		return
	}
	s.finishEvents(leaseCtx, requestCtx, scope, prepared, events, stream)
}

func (s *Service) finishEvents(
	runCtx, requestCtx context.Context,
	scope tenancy.AccessScope,
	prepared buildermodel.PreparedRun,
	events <-chan observabilitymodel.Event,
	stream chan<- builderdto.StreamEvent,
) {
	aggregate := eventAggregate{}
	for event := range events {
		aggregate.consume(event)
		sendObserved(requestCtx, stream, builderdto.StreamEvent{
			Type: "workflow_event", RunID: prepared.Run.RunID,
			MessageID:      prepared.AssistantTurn.TurnUID,
			ConversationID: prepared.Thread.ThreadID, WorkflowEvent: event,
		})
	}
	if runCtx.Err() != nil && !aggregate.waitingHuman {
		s.failRun(context.WithoutCancel(runCtx), requestCtx, scope, prepared, stream, "run_interrupted", runCtx.Err())
		return
	}
	metadata := aggregate.metadata()
	if aggregate.waitingHuman {
		if err := s.repository.MarkRunWaitingHuman(
			runCtx, scope, prepared.Thread.ThreadID, prepared.Run.RunID,
			s.leaseOwner, aggregate.content(), metadata,
		); err != nil {
			s.failRun(runCtx, requestCtx, scope, prepared, stream, "persistence_failed", err)
			return
		}
		sendObserved(requestCtx, stream, terminalEvent(
			"run_waiting_human", prepared, chatmodel.RunStatusWaitingHuman,
			aggregate.content(), "", "",
		))
		return
	}
	if !aggregate.endCompleted {
		message := aggregate.failure
		if message == "" {
			message = "Builder workflow ended without a completed End node"
		}
		s.failRun(runCtx, requestCtx, scope, prepared, stream, "workflow_failed", errors.New(message))
		return
	}
	result := chatmodel.RunResult{
		Status: chatmodel.RunStatusCompleted, Content: aggregate.content(), Metadata: metadata,
	}
	if err := s.repository.CompleteRun(
		runCtx, scope, prepared.Thread.ThreadID, prepared.Run.RunID, s.leaseOwner, result,
	); err != nil {
		sendObserved(requestCtx, stream, terminalEvent(
			"run_failed", prepared, chatmodel.RunStatusFailed, "",
			"persistence_failed", "failed to persist Builder result",
		))
		return
	}
	sendObserved(requestCtx, stream, terminalEvent(
		"run_completed", prepared, chatmodel.RunStatusCompleted, result.Content, "", "",
	))
}

func (s *Service) failRun(
	ctx, requestCtx context.Context,
	scope tenancy.AccessScope,
	prepared buildermodel.PreparedRun,
	stream chan<- builderdto.StreamEvent,
	code string,
	cause error,
) {
	status := chatmodel.RunStatusFailed
	eventType := "run_failed"
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) ||
		code == "run_interrupted" {
		status = chatmodel.RunStatusInterrupted
		eventType = "run_interrupted"
	}
	_ = s.repository.CompleteRun(
		ctx, scope, prepared.Thread.ThreadID, prepared.Run.RunID, s.leaseOwner,
		chatmodel.RunResult{Status: status, ErrorCode: code, ErrorMessage: cause.Error()},
	)
	sendObserved(requestCtx, stream, terminalEvent(
		eventType, prepared, status, "", code, cause.Error(),
	))
}

func (s *Service) startHeartbeat(
	ctx context.Context,
	cancel context.CancelFunc,
	scope tenancy.AccessScope,
	prepared buildermodel.PreparedRun,
) func() {
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(s.heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := s.repository.RenewRunLease(
					ctx, scope, prepared.Thread.ThreadID, prepared.Run.RunID,
					s.leaseOwner, time.Now().UTC().Add(s.leaseDuration),
				); err != nil {
					cancel()
					return
				}
			case <-stop:
				return
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

func newLeaseOwner() string {
	return fmt.Sprintf("builder-%d", time.Now().UTC().UnixNano())
}

func personalScope(ctx context.Context) (tenancy.AccessScope, error) {
	scope, err := tenancy.RequireUser(ctx)
	if err != nil {
		return tenancy.AccessScope{}, err
	}
	if scope.Role == tenancy.RolePlatformAdmin || scope.OrganizationID == "" {
		return tenancy.AccessScope{}, tenancy.ErrForbidden
	}
	return scope, nil
}

type cursorPayload struct {
	Time time.Time `json:"t"`
	ID   uint64    `json:"i"`
}

func encodeCursor(timestamp time.Time, id uint64) string {
	raw, _ := json.Marshal(cursorPayload{Time: timestamp.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(value string) (*cursorPayload, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid cursor", ErrInvalidRequest)
	}
	var payload cursorPayload
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Time.IsZero() || payload.ID == 0 {
		return nil, fmt.Errorf("%w: invalid cursor", ErrInvalidRequest)
	}
	return &payload, nil
}

func decodeThreadCursor(value string) (*buildermodel.ThreadCursor, error) {
	payload, err := decodeCursor(value)
	if err != nil || payload == nil {
		return nil, err
	}
	return &buildermodel.ThreadCursor{UpdatedAt: payload.Time, ID: payload.ID}, nil
}

func decodeTurnCursor(value string) (*buildermodel.TurnCursor, error) {
	payload, err := decodeCursor(value)
	if err != nil || payload == nil {
		return nil, err
	}
	return &buildermodel.TurnCursor{CreatedAt: payload.Time, ID: payload.ID}, nil
}

func normalizeLimit(limit, fallback int) int {
	if limit <= 0 {
		return fallback
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func threadDTO(thread buildermodel.Thread) builderdto.Thread {
	return builderdto.Thread{
		ThreadID: thread.ThreadID, TargetAgentUID: thread.TargetAgentUID,
		Title: thread.Title, Status: thread.Status, LastRunID: thread.LastRunID,
		LastMessageAt: thread.LastMessageAt, CreatedAt: thread.CreatedAt, UpdatedAt: thread.UpdatedAt,
	}
}

func turnDTO(turn buildermodel.Turn) builderdto.Turn {
	return builderdto.Turn{
		TurnID: turn.TurnUID, RunID: turn.RunID, Role: turn.Role,
		Status: turn.Status, Content: turn.Content,
		Metadata:  append(json.RawMessage(nil), turn.Metadata...),
		ErrorCode: turn.ErrorCode, ErrorMessage: turn.ErrorMessage,
		CreatedAt: turn.CreatedAt, UpdatedAt: turn.UpdatedAt,
	}
}

func streamEvent(eventType string, prepared buildermodel.PreparedRun) builderdto.StreamEvent {
	return builderdto.StreamEvent{
		Type: eventType, RunID: prepared.Run.RunID,
		MessageID:      prepared.AssistantTurn.TurnUID,
		ConversationID: prepared.Thread.ThreadID, Status: prepared.Run.Status,
	}
}

func idempotentEvent(prepared buildermodel.PreparedRun) builderdto.StreamEvent {
	eventType := "run_status"
	switch prepared.Run.Status {
	case chatmodel.RunStatusCompleted:
		eventType = "run_completed"
	case chatmodel.RunStatusFailed:
		eventType = "run_failed"
	case chatmodel.RunStatusInterrupted:
		eventType = "run_interrupted"
	case chatmodel.RunStatusWaitingHuman:
		eventType = "run_waiting_human"
	}
	return terminalEvent(
		eventType, prepared, prepared.Run.Status, prepared.AssistantTurn.Content,
		prepared.Run.ErrorCode, prepared.Run.ErrorMessage,
	)
}

func terminalEvent(
	eventType string,
	prepared buildermodel.PreparedRun,
	status, content, code, message string,
) builderdto.StreamEvent {
	return builderdto.StreamEvent{
		Type: eventType, RunID: prepared.Run.RunID,
		MessageID:      prepared.AssistantTurn.TurnUID,
		ConversationID: prepared.Thread.ThreadID, Status: status, Content: content,
		ErrorCode: code, ErrorMessage: message,
	}
}

func sendObserved(ctx context.Context, stream chan<- builderdto.StreamEvent, event builderdto.StreamEvent) {
	select {
	case stream <- event:
	case <-ctx.Done():
	}
}

type eventAggregate struct {
	text          strings.Builder
	think         strings.Builder
	todos         any
	endOutput     any
	failure       string
	waitingOutput any
	endCompleted  bool
	waitingHuman  bool
}

func (a *eventAggregate) consume(event observabilitymodel.Event) {
	switch event.Type {
	case "text_delta":
		a.text.WriteString(event.Delta)
	case "text_reset":
		a.text.Reset()
	case "think_delta":
		a.think.WriteString(event.Delta)
	case "todo_update":
		a.todos = event.Todos
	}
	if event.Status == observabilitymodel.EventStatusFailed {
		a.failure = event.Error
	}
	if event.Status == observabilitymodel.EventStatusWaitingHuman {
		a.waitingHuman = true
		a.waitingOutput = event.Output
	}
	if event.NodeType == string(agentdsldto.NodeTypeEnd) &&
		event.Status == observabilitymodel.EventStatusCompleted {
		a.endCompleted = true
		a.endOutput = event.Output
	}
}

func (a *eventAggregate) content() string {
	if a.endCompleted {
		return outputText(a.endOutput)
	}
	return a.text.String()
}

func (a *eventAggregate) metadata() []byte {
	value := map[string]any{}
	if a.think.Len() > 0 {
		value["think"] = a.think.String()
	}
	if a.todos != nil {
		value["todos"] = a.todos
	}
	if a.waitingOutput != nil {
		value["waiting_human"] = a.waitingOutput
	}
	if len(value) == 0 {
		return nil
	}
	raw, _ := json.Marshal(value)
	return raw
}

func outputText(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	if object, ok := value.(map[string]any); ok {
		for _, key := range []string{"answer", "text", "output", "result"} {
			if text, ok := object[key].(string); ok {
				return text
			}
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(raw)
}
