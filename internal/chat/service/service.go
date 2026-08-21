// Package service coordinates tenant-scoped Chat persistence and workflows.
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
	chatdto "ontofly/internal/chat/dto"
	"ontofly/internal/chat/model"
	chatrepo "ontofly/internal/chat/repo"
	observabilitymodel "ontofly/internal/observability/model"
	"ontofly/internal/tenancy"
	workflowdto "ontofly/internal/workflow/dto"
)

const (
	defaultRunTimeout        = 30 * time.Minute
	defaultLeaseDuration     = 90 * time.Second
	defaultHeartbeatInterval = 30 * time.Second
)

var (
	ErrActiveRun      = chatrepo.ErrActiveRun
	ErrInvalidRequest = errors.New("invalid request")
)

type Repository interface {
	Create(context.Context, tenancy.AccessScope, string, string) (*model.Chat, error)
	Get(context.Context, tenancy.AccessScope, string) (*model.Chat, error)
	List(context.Context, tenancy.AccessScope, string, *model.ChatCursor, int) ([]model.Chat, error)
	ListMessages(context.Context, tenancy.AccessScope, string, *model.MessageCursor, int) ([]model.Message, error)
	Archive(context.Context, tenancy.AccessScope, string) error
	PrepareMessage(context.Context, tenancy.AccessScope, string, string, string) (*model.PreparedRun, error)
	PrepareResume(context.Context, tenancy.AccessScope, string, string, string, time.Time) (*model.PreparedRun, error)
	MarkRunRunning(context.Context, tenancy.AccessScope, string, string, string, time.Time) error
	RenewRunLease(context.Context, tenancy.AccessScope, string, string, string, time.Time) error
	MarkRunWaitingHuman(context.Context, tenancy.AccessScope, string, string, string, string, []byte) error
	CompleteRun(context.Context, tenancy.AccessScope, string, string, string, model.RunResult) error
}

func (s *Service) ResumeRun(
	requestCtx context.Context,
	chatID string,
	runID string,
	request chatdto.ResumeRunRequest,
) (<-chan chatdto.StreamEvent, error) {
	scope, err := personalScope(requestCtx)
	if err != nil {
		return nil, err
	}
	prepared, err := s.repository.PrepareResume(
		requestCtx, scope, chatID, runID, s.leaseOwner, time.Now().UTC().Add(s.leaseDuration),
	)
	if err != nil {
		return nil, err
	}
	stream := make(chan chatdto.StreamEvent, 32)
	stream <- streamEvent("run_resumed", *prepared)
	background := context.WithoutCancel(requestCtx)
	runCtx, cancel := context.WithTimeout(background, s.runTimeout)
	go func() {
		defer cancel()
		defer close(stream)
		runCtx = tenancy.ContextWithRunScope(runCtx, tenancy.RunScope{
			OrganizationID:   scope.OrganizationID,
			UserID:           scope.UserID,
			ConversationType: tenancy.ConversationTypeChat,
			ConversationID:   prepared.Chat.ChatID,
			SessionID:        prepared.Run.SessionID,
			RunID:            prepared.Run.RunID,
			AgentUID:         prepared.Run.AgentUID,
		})
		stopHeartbeat := s.startHeartbeat(runCtx, cancel, scope, *prepared)
		defer stopHeartbeat()
		events, resumeErr := s.workflow.Resume(runCtx, runID, workflowdto.ResumeRequest{
			HumanInput: request.HumanInput, Option: request.Option,
		})
		if resumeErr != nil {
			s.failRun(runCtx, requestCtx, scope, *prepared, stream, "resume_failed", resumeErr)
			return
		}
		s.finishEvents(runCtx, requestCtx, scope, *prepared, events, stream)
	}()
	return stream, nil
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
		repository: repository, workflow: workflow, runTimeout: defaultRunTimeout,
		leaseOwner: newLeaseOwner(), leaseDuration: defaultLeaseDuration,
		heartbeatInterval: defaultHeartbeatInterval,
	}
}

func (s *Service) Create(ctx context.Context, request chatdto.CreateChatRequest) (*chatdto.Chat, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.AgentID) == "" {
		return nil, fmt.Errorf("%w: agent_id is required", ErrInvalidRequest)
	}
	chat, err := s.repository.Create(ctx, scope, request.AgentID, request.Title)
	if err != nil {
		return nil, err
	}
	result := chatDTO(*chat)
	return &result, nil
}

func (s *Service) Get(ctx context.Context, chatID string) (*chatdto.Chat, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return nil, err
	}
	chat, err := s.repository.Get(ctx, scope, chatID)
	if err != nil {
		return nil, err
	}
	result := chatDTO(*chat)
	return &result, nil
}

func (s *Service) List(ctx context.Context, status, cursor string, limit int) (chatdto.ChatPage, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return chatdto.ChatPage{}, err
	}
	if status != "" && status != model.ChatStatusActive && status != model.ChatStatusArchived {
		return chatdto.ChatPage{}, fmt.Errorf("%w: invalid Chat status", ErrInvalidRequest)
	}
	limit = normalizeLimit(limit, 20)
	decoded, err := decodeChatCursor(cursor)
	if err != nil {
		return chatdto.ChatPage{}, err
	}
	chats, err := s.repository.List(ctx, scope, status, decoded, limit+1)
	if err != nil {
		return chatdto.ChatPage{}, err
	}
	page := chatdto.ChatPage{Chats: make([]chatdto.Chat, 0, min(limit, len(chats)))}
	for _, chat := range chats[:min(limit, len(chats))] {
		page.Chats = append(page.Chats, chatDTO(chat))
	}
	if len(chats) > limit {
		last := chats[limit-1]
		page.NextCursor = encodeCursor(last.UpdatedAt, last.ID)
	}
	return page, nil
}

func (s *Service) ListMessages(ctx context.Context, chatID, before string, limit int) (chatdto.MessagePage, error) {
	scope, err := personalScope(ctx)
	if err != nil {
		return chatdto.MessagePage{}, err
	}
	limit = normalizeLimit(limit, 50)
	decoded, err := decodeMessageCursor(before)
	if err != nil {
		return chatdto.MessagePage{}, err
	}
	messages, err := s.repository.ListMessages(ctx, scope, chatID, decoded, limit+1)
	if err != nil {
		return chatdto.MessagePage{}, err
	}
	page := chatdto.MessagePage{Messages: make([]chatdto.Message, 0, min(limit, len(messages)))}
	for _, message := range messages[:min(limit, len(messages))] {
		page.Messages = append(page.Messages, messageDTO(message))
	}
	if len(messages) > limit {
		last := messages[limit-1]
		page.NextBefore = encodeCursor(last.CreatedAt, last.ID)
	}
	return page, nil
}

func (s *Service) Archive(ctx context.Context, chatID string) error {
	scope, err := personalScope(ctx)
	if err != nil {
		return err
	}
	return s.repository.Archive(ctx, scope, chatID)
}

func (s *Service) SendMessage(
	requestCtx context.Context,
	chatID string,
	request chatdto.SendMessageRequest,
) (<-chan chatdto.StreamEvent, error) {
	scope, err := personalScope(requestCtx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.Content) == "" || strings.TrimSpace(request.ClientRequestID) == "" {
		return nil, fmt.Errorf("%w: content and client_request_id are required", ErrInvalidRequest)
	}
	prepared, err := s.repository.PrepareMessage(
		requestCtx, scope, chatID, request.Content, request.ClientRequestID,
	)
	if err != nil {
		return nil, err
	}
	stream := make(chan chatdto.StreamEvent, 32)
	stream <- streamEvent("run_started", *prepared)
	if prepared.Idempotent {
		stream <- idempotentEvent(*prepared)
		close(stream)
		return stream, nil
	}

	background := context.WithoutCancel(requestCtx)
	runCtx, cancel := context.WithTimeout(background, s.runTimeout)
	go func() {
		defer cancel()
		defer close(stream)
		defer func() {
			if recovered := recover(); recovered != nil {
				s.failRun(
					context.WithoutCancel(runCtx), requestCtx, scope, *prepared, stream,
					"run_panic", fmt.Errorf("Chat Run panic: %v", recovered),
				)
			}
		}()
		s.execute(runCtx, requestCtx, scope, *prepared, request.Variables, stream)
	}()
	return stream, nil
}

func (s *Service) execute(
	runCtx context.Context,
	requestCtx context.Context,
	scope tenancy.AccessScope,
	prepared model.PreparedRun,
	variables map[string]any,
	stream chan<- chatdto.StreamEvent,
) {
	if err := s.repository.MarkRunRunning(
		runCtx, scope, prepared.Chat.ChatID, prepared.Run.RunID,
		s.leaseOwner, time.Now().UTC().Add(s.leaseDuration),
	); err != nil {
		s.failRun(runCtx, requestCtx, scope, prepared, stream, "run_start_failed", err)
		return
	}
	leaseCtx, cancelLease := context.WithCancel(runCtx)
	defer cancelLease()
	leaseCtx = tenancy.ContextWithRunScope(leaseCtx, tenancy.RunScope{
		OrganizationID:   scope.OrganizationID,
		UserID:           scope.UserID,
		ConversationType: tenancy.ConversationTypeChat,
		ConversationID:   prepared.Chat.ChatID,
		SessionID:        prepared.Run.SessionID,
		RunID:            prepared.Run.RunID,
		AgentUID:         prepared.Run.AgentUID,
	})
	stopHeartbeat := s.startHeartbeat(leaseCtx, cancelLease, scope, prepared)
	defer stopHeartbeat()
	events, err := s.workflow.RunPinned(
		leaseCtx,
		prepared.Run.RunID,
		prepared.Run.AgentUID,
		prepared.Run.DefinitionRecordID,
		workflowdto.RunRequest{
			Input: buildWorkflowInput(prepared.UserMessage.Content, variables), SessionID: prepared.Run.SessionID,
		},
	)
	if err != nil {
		s.failRun(runCtx, requestCtx, scope, prepared, stream, "workflow_start_failed", err)
		return
	}
	s.finishEvents(leaseCtx, requestCtx, scope, prepared, events, stream)
}

func (s *Service) finishEvents(
	runCtx context.Context,
	requestCtx context.Context,
	scope tenancy.AccessScope,
	prepared model.PreparedRun,
	events <-chan observabilitymodel.Event,
	stream chan<- chatdto.StreamEvent,
) {
	aggregate := eventAggregate{}
	for event := range events {
		aggregate.consume(event)
		sendObserved(requestCtx, stream, chatdto.StreamEvent{
			Type: "workflow_event", RunID: prepared.Run.RunID,
			MessageID:      prepared.AssistantMessage.MessageUID,
			ConversationID: prepared.Chat.ChatID, WorkflowEvent: event,
		})
	}
	if runCtx.Err() != nil && !aggregate.waitingHuman {
		s.failRun(context.WithoutCancel(runCtx), requestCtx, scope, prepared, stream, "run_interrupted", runCtx.Err())
		return
	}
	metadata := aggregate.metadata()
	if aggregate.waitingHuman {
		if err := s.repository.MarkRunWaitingHuman(
			runCtx, scope, prepared.Chat.ChatID, prepared.Run.RunID,
			s.leaseOwner, aggregate.content(), metadata,
		); err != nil {
			s.failRun(runCtx, requestCtx, scope, prepared, stream, "persistence_failed", err)
			return
		}
		sendObserved(requestCtx, stream, terminalEvent("run_waiting_human", prepared, model.RunStatusWaitingHuman, aggregate.content(), "", ""))
		return
	}
	if !aggregate.endCompleted {
		message := aggregate.failure
		if message == "" {
			message = "workflow ended without a completed End node"
		}
		s.failRun(runCtx, requestCtx, scope, prepared, stream, "workflow_failed", errors.New(message))
		return
	}
	result := model.RunResult{Status: model.RunStatusCompleted, Content: aggregate.content(), Metadata: metadata}
	if err := s.repository.CompleteRun(
		runCtx, scope, prepared.Chat.ChatID, prepared.Run.RunID, s.leaseOwner, result,
	); err != nil {
		sendObserved(requestCtx, stream, terminalEvent("run_failed", prepared, model.RunStatusFailed, "", "persistence_failed", "failed to persist workflow result"))
		return
	}
	sendObserved(requestCtx, stream, terminalEvent("run_completed", prepared, model.RunStatusCompleted, result.Content, "", ""))
}

func (s *Service) failRun(
	ctx context.Context,
	requestCtx context.Context,
	scope tenancy.AccessScope,
	prepared model.PreparedRun,
	stream chan<- chatdto.StreamEvent,
	code string,
	cause error,
) {
	message := cause.Error()
	status := model.RunStatusFailed
	eventType := "run_failed"
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) || code == "run_interrupted" {
		status = model.RunStatusInterrupted
		eventType = "run_interrupted"
	}
	_ = s.repository.CompleteRun(ctx, scope, prepared.Chat.ChatID, prepared.Run.RunID, s.leaseOwner, model.RunResult{
		Status: status, ErrorCode: code, ErrorMessage: message,
	})
	sendObserved(requestCtx, stream, terminalEvent(eventType, prepared, status, "", code, message))
}

func (s *Service) startHeartbeat(
	ctx context.Context,
	cancel context.CancelFunc,
	scope tenancy.AccessScope,
	prepared model.PreparedRun,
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
					ctx, scope, prepared.Chat.ChatID, prepared.Run.RunID,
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
	return fmt.Sprintf("ontofly-%d", time.Now().UTC().UnixNano())
}

type cursorPayload struct {
	Time time.Time `json:"t"`
	ID   uint64    `json:"i"`
}

func encodeCursor(timestamp time.Time, id uint64) string {
	raw, _ := json.Marshal(cursorPayload{Time: timestamp.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeChatCursor(value string) (*model.ChatCursor, error) {
	payload, err := decodeCursor(value)
	if err != nil || payload == nil {
		return nil, err
	}
	return &model.ChatCursor{UpdatedAt: payload.Time, ID: payload.ID}, nil
}

func decodeMessageCursor(value string) (*model.MessageCursor, error) {
	payload, err := decodeCursor(value)
	if err != nil || payload == nil {
		return nil, err
	}
	return &model.MessageCursor{CreatedAt: payload.Time, ID: payload.ID}, nil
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

func normalizeLimit(limit, fallback int) int {
	if limit <= 0 {
		return fallback
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func chatDTO(chat model.Chat) chatdto.Chat {
	return chatdto.Chat{
		ChatID: chat.ChatID, AgentUID: chat.AgentUID, Title: chat.Title,
		Status: chat.Status, LastRunID: chat.LastRunID,
		LastMessageAt: chat.LastMessageAt, CreatedAt: chat.CreatedAt, UpdatedAt: chat.UpdatedAt,
	}
}

func messageDTO(message model.Message) chatdto.Message {
	return chatdto.Message{
		MessageID: message.MessageUID, RunID: message.RunID, Role: message.Role,
		Status: message.Status, Content: message.Content,
		Metadata:  append(json.RawMessage(nil), message.Metadata...),
		ErrorCode: message.ErrorCode, ErrorMessage: message.ErrorMessage,
		CreatedAt: message.CreatedAt, UpdatedAt: message.UpdatedAt,
	}
}

func buildWorkflowInput(content string, variables map[string]any) any {
	if len(variables) == 0 {
		return content
	}
	input := make(map[string]any, len(variables)+3)
	for key, value := range variables {
		input[key] = value
	}
	for _, key := range []string{"input", "query", "content"} {
		if _, exists := input[key]; !exists {
			input[key] = content
		}
	}
	return input
}

func streamEvent(eventType string, prepared model.PreparedRun) chatdto.StreamEvent {
	return chatdto.StreamEvent{
		Type: eventType, RunID: prepared.Run.RunID,
		MessageID:      prepared.AssistantMessage.MessageUID,
		ConversationID: prepared.Chat.ChatID, Status: prepared.Run.Status,
	}
}

func idempotentEvent(prepared model.PreparedRun) chatdto.StreamEvent {
	eventType := "run_status"
	switch prepared.Run.Status {
	case model.RunStatusCompleted:
		eventType = "run_completed"
	case model.RunStatusFailed:
		eventType = "run_failed"
	case model.RunStatusInterrupted:
		eventType = "run_interrupted"
	case model.RunStatusWaitingHuman:
		eventType = "run_waiting_human"
	}
	return terminalEvent(
		eventType, prepared, prepared.Run.Status, prepared.AssistantMessage.Content,
		prepared.Run.ErrorCode, prepared.Run.ErrorMessage,
	)
}

func terminalEvent(
	eventType string,
	prepared model.PreparedRun,
	status, content, code, message string,
) chatdto.StreamEvent {
	return chatdto.StreamEvent{
		Type: eventType, RunID: prepared.Run.RunID,
		MessageID:      prepared.AssistantMessage.MessageUID,
		ConversationID: prepared.Chat.ChatID, Status: status, Content: content,
		ErrorCode: code, ErrorMessage: message,
	}
}

func sendObserved(requestCtx context.Context, stream chan<- chatdto.StreamEvent, event chatdto.StreamEvent) {
	select {
	case stream <- event:
	case <-requestCtx.Done():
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
