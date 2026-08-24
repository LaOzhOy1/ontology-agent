// Package service executes workflow graphs.
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	agentdsldto "ontofly/internal/agentdsl/dto"
	agentrundto "ontofly/internal/agentrun/dto"
	agentrunmodel "ontofly/internal/agentrun/model"
	"ontofly/internal/fundary"
	observabilitymodel "ontofly/internal/observability/model"
	ontologymodel "ontofly/internal/ontology/model"
	ruleengine "ontofly/internal/rule/engine"
	skilldto "ontofly/internal/skill/dto"
	"ontofly/internal/tenancy"
	workflowcode "ontofly/internal/workflow/code"
	"ontofly/internal/workflow/condition"
	workflowdto "ontofly/internal/workflow/dto"
	"ontofly/internal/workflow/variables"
	"ontofly/pkg/logger"
)

const (
	forErrorTerminated     = "terminated"
	forErrorContinue       = "continue-on-error"
	forErrorRemoveAbnormal = "remove-abnormal-output"
)

// DSLReader provides published definitions and editable drafts. Implementations
// that distinguish editable from runnable drafts should also implement
// runnableDraftReader so execution never bypasses runtime validation.
type DSLReader interface {
	GetDefinition(ctx context.Context, agentID string) (*agentdsldto.AgentDefinition, error)
	GetDraft(ctx context.Context, agentID string) (*agentdsldto.AgentDefinition, error)
}

type runnableDraftReader interface {
	GetRunnableDraft(ctx context.Context, agentID string) (*agentdsldto.AgentDefinition, error)
}

type pinnedDefinitionReader interface {
	GetDefinitionRecord(ctx context.Context, agentUID string, recordID uint64) (*agentdsldto.AgentDefinition, error)
}

// AgentRunner executes one agent node and resumes suspended ones.
type AgentRunner interface {
	RunAgent(ctx context.Context, request agentrundto.RunAgentRequest) (*agentrundto.RunAgentResponse, error)
	ResumeAgent(ctx context.Context, request agentrundto.ResumeAgentRequest) (*agentrundto.RunAgentResponse, error)
}

type EventSink interface {
	RecordEvent(ctx context.Context, event observabilitymodel.Event) error
}

type SnapshotStore interface {
	Save(ctx context.Context, snapshot agentrunmodel.RunSnapshot) error
	Get(ctx context.Context, runID string) (*agentrunmodel.RunSnapshot, error)
	Delete(ctx context.Context, runID string) error
}

// ChatVariableStore loads and persists conversation variables that survive
// across runs of the same session.
type ChatVariableStore interface {
	Load(ctx context.Context, sessionID string) (map[string]any, error)
	Save(ctx context.Context, sessionID string, values map[string]any) error
}

// OntologyArtifactStore resolves an Agent's registry reference to the trusted,
// sanitized ontology and mapping pair produced by the ingest stage.
type OntologyArtifactStore interface {
	GetArtifacts(ctx context.Context, namespace, ontologyID, version string) (*ontologymodel.ArtifactBundle, error)
}

// SkillDispatcher executes deterministic workflow Tool nodes through the same
// allow-list and handlers used by Agent tool calls.
type SkillDispatcher interface {
	Dispatch(ctx context.Context, request skilldto.DispatchRequest) (*skilldto.DispatchResponse, error)
}

// FundaryCatalogLoader resolves a pipeline to its pre-compiled capability catalog.
type FundaryCatalogLoader interface {
	GetCapabilityCatalog(ctx context.Context, pipelineID string, applyRules bool) (*fundary.CatalogResponse, error)
}

// Service coordinates workflow execution.
type Service struct {
	dslReader         DSLReader
	agentRunner       AgentRunner
	codeRunner        workflowcode.Runner
	logger            *logger.Logger
	maxParallelNodes  int
	eventSink         EventSink
	snapshotStore     SnapshotStore
	chatVarStore      ChatVariableStore
	ontologyArtifacts OntologyArtifactStore
	fundaryCatalogs   FundaryCatalogLoader
	skillDispatcher   SkillDispatcher
	ruleRepo          ruleengine.ActiveRuleLister
}

// WithOntologyArtifacts connects runtime Agent bindings to published registry artifacts.
func (s *Service) WithOntologyArtifacts(store OntologyArtifactStore) *Service {
	s.ontologyArtifacts = store
	return s
}

// WithFundaryCatalogs enables fundary_pipeline bindings.
func (s *Service) WithFundaryCatalogs(loader FundaryCatalogLoader) *Service {
	s.fundaryCatalogs = loader
	return s
}

// WithSkillDispatcher enables deterministic Tool nodes.
func (s *Service) WithSkillDispatcher(dispatcher SkillDispatcher) *Service {
	s.skillDispatcher = dispatcher
	return s
}

// WithRuleRepository connects the business rule store. Once wired, every
// capability catalog handed to a runtime context is passed through the rule
// engine, so handlers always see the rule-enhanced catalog.
func (s *Service) WithRuleRepository(lister ruleengine.ActiveRuleLister) *Service {
	s.ruleRepo = lister
	return s
}

// WithChatVariableStore wires conversation variable persistence. Without it,
// chat variables are still usable within a single run but not persisted.
func (s *Service) WithChatVariableStore(store ChatVariableStore) *Service {
	s.chatVarStore = store
	return s
}

func New(dslReader DSLReader, agentRunner AgentRunner, log *logger.Logger) *Service {
	return NewWithConfig(dslReader, agentRunner, log, 4)
}

func NewWithConfig(
	dslReader DSLReader,
	agentRunner AgentRunner,
	log *logger.Logger,
	maxParallelNodes int,
	eventSink ...EventSink,
) *Service {
	if maxParallelNodes <= 0 {
		maxParallelNodes = 1
	}
	result := &Service{
		dslReader: dslReader, agentRunner: agentRunner, codeRunner: workflowcode.NewGojaRunner(),
		logger: log, maxParallelNodes: maxParallelNodes,
	}
	if len(eventSink) > 0 {
		result.eventSink = eventSink[0]
	}
	return result
}

func (s *Service) WithSnapshotStore(store SnapshotStore) *Service {
	s.snapshotStore = store
	return s
}

// WithCodeRunner replaces the local Goja runner with a remote sandbox or test double.
func (s *Service) WithCodeRunner(runner workflowcode.Runner) *Service {
	if runner != nil {
		s.codeRunner = runner
	}
	return s
}

func (s *Service) Run(
	ctx context.Context,
	agentID string,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	return s.run(ctx, agentID, request, agentrunmodel.DefinitionSourcePublished)
}

// RunPinned executes the immutable definition record selected when a durable
// conversation Run was accepted.
func (s *Service) RunPinned(
	ctx context.Context,
	runID string,
	agentUID string,
	definitionRecordID uint64,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	if strings.TrimSpace(runID) == "" {
		return nil, fmt.Errorf("run ID is required")
	}
	reader, ok := s.dslReader.(pinnedDefinitionReader)
	if !ok {
		return nil, fmt.Errorf("pinned definition loading is not supported")
	}
	definition, err := reader.GetDefinitionRecord(ctx, agentUID, definitionRecordID)
	if err != nil {
		return nil, err
	}
	return s.runDefinition(ctx, runID, agentUID, request, agentrunmodel.DefinitionSourcePublished, definitionRecordID, definition)
}

// RunDraft executes the current editable draft for workflow debugging.
func (s *Service) RunDraft(
	ctx context.Context,
	agentID string,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	return s.run(ctx, agentID, request, agentrunmodel.DefinitionSourceDraft)
}

func (s *Service) run(
	ctx context.Context,
	agentID string,
	request workflowdto.RunRequest,
	definitionSource agentrunmodel.DefinitionSource,
) (<-chan observabilitymodel.Event, error) {
	definition, err := s.loadDefinition(ctx, agentID, definitionSource)
	if err != nil {
		return nil, err
	}
	runID, err := s.newRunID()
	if err != nil {
		return nil, err
	}
	return s.runDefinition(ctx, runID, agentID, request, definitionSource, 0, definition)
}

func (s *Service) runDefinition(
	ctx context.Context,
	runID string,
	agentID string,
	request workflowdto.RunRequest,
	definitionSource agentrunmodel.DefinitionSource,
	definitionRecordID uint64,
	definition *agentdsldto.AgentDefinition,
) (<-chan observabilitymodel.Event, error) {
	ctx = ensureRunScope(ctx, runID, agentID, request.SessionID)
	input, err := applyTriggerDefaults(definition, request.Input)
	if err != nil {
		events := make(chan observabilitymodel.Event)
		run := graphRun{
			runID: runID, agentID: agentID, definitionSource: definitionSource,
			definitionRecordID: definitionRecordID, sessionID: request.SessionID, input: request.Input,
		}
		go func() {
			defer close(events)
			s.emitGraphFailure(withSessionID(ctx, request.SessionID), run, request.Input, err, events)
		}()
		return events, nil
	}
	toolRuntime, err := s.ontologyToolRuntime(ctx, agentID, request.SessionID, definition)
	if err != nil {
		return nil, err
	}
	events := make(chan observabilitymodel.Event)
	ctx = withSessionID(ctx, request.SessionID)
	run := graphRun{
		runID: runID, agentID: agentID, definitionSource: definitionSource,
		definitionRecordID: definitionRecordID,
		sessionID:          request.SessionID, input: input,
		toolRuntime: toolRuntime,
	}
	s.initChatVars(ctx, &run, definition)
	go s.executeGraph(ctx, run, definition, input, events)
	return events, nil
}

// applyTriggerDefaults fills declared trigger input defaults into a map input
// and rejects runs missing a required field. Non-map inputs and definitions
// without declared variables pass through unchanged for backward compatibility.
func applyTriggerDefaults(definition *agentdsldto.AgentDefinition, input any) (any, error) {
	var trigger *agentdsldto.TriggerConfig
	for _, node := range definition.Nodes {
		if node.Type == agentdsldto.NodeTypeTrigger && node.TriggerConfig != nil {
			trigger = node.TriggerConfig
			break
		}
	}
	if trigger == nil || len(trigger.Variables) == 0 {
		return input, nil
	}
	inputMap, ok := input.(map[string]any)
	if !ok {
		// A single scalar input cannot satisfy named fields; leave it be so
		// simple single-input workflows keep working.
		return input, nil
	}
	merged := make(map[string]any, len(inputMap)+len(trigger.Variables))
	for key, value := range inputMap {
		merged[key] = value
	}
	for _, variable := range trigger.Variables {
		if _, present := merged[variable.Name]; present {
			continue
		}
		if variable.Default != nil {
			merged[variable.Name] = variable.Default
			continue
		}
		if variable.Required {
			return nil, fmt.Errorf("required trigger input %q is missing", variable.Name)
		}
	}
	return merged, nil
}

// initChatVars seeds the run's conversation variable pool from persistent
// storage and fills in declared defaults for variables not yet stored.
func (s *Service) initChatVars(ctx context.Context, run *graphRun, definition *agentdsldto.AgentDefinition) {
	pool := map[string]any{}
	if s.chatVarStore != nil {
		if loaded, err := s.chatVarStore.Load(ctx, run.sessionID); err != nil {
			if s.logger != nil {
				s.logger.Error(ctx, "load chat variables failed", "session_id", run.sessionID, "error", err)
			}
		} else {
			for name, value := range loaded {
				pool[name] = value
			}
		}
	}
	for _, decl := range definition.ChatVariables {
		if _, ok := pool[decl.Name]; !ok {
			pool[decl.Name] = decl.Default
		}
	}
	run.chatVars = pool
	run.chatVarMu = &sync.Mutex{}
	run.chatVarSet = len(definition.ChatVariables) > 0

	env := make(map[string]any, len(definition.EnvironmentVariables))
	for _, decl := range definition.EnvironmentVariables {
		env[decl.Name] = decl.Value
	}
	run.envVars = env
}

// persistChatVars flushes the run's conversation variables back to storage so
// the next run of the same session reuses them.
func (s *Service) persistChatVars(ctx context.Context, run graphRun) {
	if s.chatVarStore == nil || !run.chatVarSet || run.sessionID == "" {
		return
	}
	if err := s.chatVarStore.Save(ctx, run.sessionID, run.chatSnapshot()); err != nil && s.logger != nil {
		s.logger.Error(ctx, "save chat variables failed", "session_id", run.sessionID, "error", err)
	}
}

func (s *Service) Resume(
	ctx context.Context,
	runID string,
	request workflowdto.ResumeRequest,
) (<-chan observabilitymodel.Event, error) {
	if s.snapshotStore == nil {
		return nil, fmt.Errorf("snapshot store is not configured")
	}
	snapshot, err := s.snapshotStore.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if snapshot.State != agentrunmodel.RunStateWaitingHuman {
		return nil, fmt.Errorf("run %q is not waiting for human input", runID)
	}
	ctx = ensureRunScope(ctx, snapshot.RunID, snapshot.AgentID, snapshot.SessionID)
	definitionSource := snapshot.DefinitionSource
	if definitionSource == "" {
		definitionSource = agentrunmodel.DefinitionSourcePublished
	}
	var definition *agentdsldto.AgentDefinition
	if snapshot.DefinitionRecordID != 0 {
		reader, ok := s.dslReader.(pinnedDefinitionReader)
		if !ok {
			return nil, fmt.Errorf("pinned definition loading is not supported")
		}
		definition, err = reader.GetDefinitionRecord(ctx, snapshot.AgentID, snapshot.DefinitionRecordID)
	} else {
		definition, err = s.loadDefinition(ctx, snapshot.AgentID, definitionSource)
	}
	if err != nil {
		return nil, err
	}
	toolRuntime, err := s.ontologyToolRuntime(ctx, snapshot.AgentID, snapshot.SessionID, definition)
	if err != nil {
		return nil, err
	}
	events := make(chan observabilitymodel.Event)
	ctx = withSessionID(ctx, snapshot.SessionID)
	run := graphRun{
		runID: snapshot.RunID, agentID: snapshot.AgentID, definitionSource: definitionSource,
		definitionRecordID: snapshot.DefinitionRecordID,
		sessionID:          snapshot.SessionID, input: snapshot.Input,
		toolRuntime: toolRuntime,
	}
	s.initChatVars(ctx, &run, definition)
	go s.resumeGraph(ctx, run, definition, *snapshot, resumeHumanInput(request), events)
	return events, nil
}

func resumeHumanInput(request workflowdto.ResumeRequest) string {
	if request.Option.ID == "" && request.Option.Label == "" && request.Option.Value == nil {
		return request.HumanInput
	}
	payload := map[string]any{
		"human_input": request.HumanInput,
		"option":      request.Option,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return request.HumanInput
	}
	return string(encoded)
}

// RunNode executes one node with sys.input populated from the debug request.
func (s *Service) RunNode(
	ctx context.Context,
	agentID string,
	nodeID string,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	return s.runNodeFromSource(ctx, agentID, nodeID, request, agentrunmodel.DefinitionSourcePublished)
}

// RunDraftNode executes one node from the current editable draft.
func (s *Service) RunDraftNode(
	ctx context.Context,
	agentID string,
	nodeID string,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	return s.runNodeFromSource(ctx, agentID, nodeID, request, agentrunmodel.DefinitionSourceDraft)
}

func (s *Service) runNodeFromSource(
	ctx context.Context,
	agentID string,
	nodeID string,
	request workflowdto.RunRequest,
	definitionSource agentrunmodel.DefinitionSource,
) (<-chan observabilitymodel.Event, error) {
	definition, err := s.loadDefinition(ctx, agentID, definitionSource)
	if err != nil {
		return nil, err
	}
	node, err := s.findNode(definition, nodeID)
	if err != nil {
		return nil, err
	}
	toolRuntime, err := s.ontologyToolRuntime(ctx, agentID, request.SessionID, definition)
	if err != nil {
		return nil, err
	}
	runID, err := s.newRunID()
	if err != nil {
		return nil, err
	}
	ctx = ensureRunScope(ctx, runID, agentID, request.SessionID)
	events := make(chan observabilitymodel.Event)
	ctx = withSessionID(ctx, request.SessionID)
	run := graphRun{
		runID: runID, agentID: agentID, definitionSource: definitionSource,
		sessionID: request.SessionID, input: request.Input, inputOverrides: request.InputOverrides,
		toolRuntime: toolRuntime,
	}
	s.initChatVars(ctx, &run, definition)
	go s.executeNodes(ctx, run, []agentdsldto.Node{node}, request.Input, events)
	return events, nil
}

func (s *Service) loadDefinition(
	ctx context.Context,
	agentID string,
	definitionSource agentrunmodel.DefinitionSource,
) (*agentdsldto.AgentDefinition, error) {
	switch definitionSource {
	case agentrunmodel.DefinitionSourceDraft:
		if reader, ok := s.dslReader.(runnableDraftReader); ok {
			return reader.GetRunnableDraft(ctx, agentID)
		}
		return s.dslReader.GetDraft(ctx, agentID)
	case agentrunmodel.DefinitionSourcePublished:
		return s.dslReader.GetDefinition(ctx, agentID)
	default:
		return nil, fmt.Errorf("unsupported definition source %q", definitionSource)
	}
}

type graphRun struct {
	runID              string
	agentID            string
	definitionSource   agentrunmodel.DefinitionSource
	definitionRecordID uint64
	sessionID          string
	input              any
	toolRuntime        agentrundto.ToolRuntimeContext
	// inputOverrides carries user-supplied values for a node's declared input
	// variables during single-node debug runs. It is nil for full graph runs.
	inputOverrides map[string]any
	// chatVars is the run-scoped, mutable conversation variable pool. It is a
	// shared reference (never reassigned) so assigner writes in one wave are
	// visible to later waves. chatVarMu guards concurrent access because a wave
	// runs its ready nodes in parallel.
	chatVars   map[string]any
	chatVarMu  *sync.Mutex
	chatVarSet bool
	// envVars is the run-scoped, read-only environment variable pool loaded from
	// the definition's top-level declarations.
	envVars map[string]any
}

// overrideInput returns the override value for a named input binding and whether
// one was supplied for this run.
func (r graphRun) overrideInput(name string) (any, bool) {
	if r.inputOverrides == nil {
		return nil, false
	}
	value, ok := r.inputOverrides[name]
	return value, ok
}

// chatSnapshot returns a stable copy of the conversation variables for building
// a per-wave variable context.
func (r graphRun) chatSnapshot() map[string]any {
	if r.chatVarMu != nil {
		r.chatVarMu.Lock()
		defer r.chatVarMu.Unlock()
	}
	snapshot := make(map[string]any, len(r.chatVars))
	for key, value := range r.chatVars {
		snapshot[key] = value
	}
	return snapshot
}

// setChatVar records an assigner write into the shared conversation pool.
func (r graphRun) setChatVar(name string, value any) {
	if r.chatVars == nil {
		return
	}
	if r.chatVarMu != nil {
		r.chatVarMu.Lock()
		defer r.chatVarMu.Unlock()
	}
	r.chatVars[name] = value
}

func (s *Service) executeNodes(
	ctx context.Context,
	run graphRun,
	nodes []agentdsldto.Node,
	input any,
	events chan<- observabilitymodel.Event,
) {
	defer close(events)
	defer s.recoverExecution(ctx, run.runID)
	current := input
	outputs := map[string]any{}
	for _, node := range nodes {
		context := variables.NewContextWithPools(input, outputs, run.chatSnapshot(), run.envVars)
		result := s.executeNode(ctx, run, node, current, context, events)
		if !result.ok {
			return
		}
		current = result.output
		outputs[node.ID] = result.output
	}
	s.persistChatVars(ctx, run)
}

func (s *Service) recoverExecution(ctx context.Context, runID string) {
	if recovered := recover(); recovered != nil && s.logger != nil {
		s.logger.Error(ctx, "workflow execution panic", "run_id", runID, "panic", recovered)
	}
}

func (s *Service) executeGraph(
	ctx context.Context,
	run graphRun,
	definition *agentdsldto.AgentDefinition,
	input any,
	events chan<- observabilitymodel.Event,
) {
	defer close(events)
	defer s.recoverExecution(ctx, run.runID)
	s.driveGraph(ctx, run, definition, input, events, graphState{})
}

func (s *Service) resumeGraph(
	ctx context.Context,
	run graphRun,
	definition *agentdsldto.AgentDefinition,
	snapshot agentrunmodel.RunSnapshot,
	humanInput string,
	events chan<- observabilitymodel.Event,
) {
	defer close(events)
	defer s.recoverExecution(ctx, run.runID)
	node, err := s.findNode(definition, snapshot.SuspendedNode)
	if err != nil {
		s.emitGraphFailure(ctx, run, run.input, err, events)
		return
	}
	config, err := agentConfig(node)
	if err != nil {
		s.emitGraphFailure(ctx, run, run.input, err, events)
		return
	}
	startedAt := time.Now().UTC()
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: node.ID, NodeType: string(node.Type),
		Status: observabilitymodel.EventStatusStarted, Timestamp: startedAt,
		Input: map[string]any{"resumed": true, "human_input": humanInput},
	})
	if s.agentRunner == nil {
		s.emitNodeFailure(ctx, run, node, humanInput, fmt.Errorf("agent runner is not configured"), 0, events)
		return
	}
	resolvedConfig := *config
	resolvedConfig.SystemPrompt = interpolateSystemPrompt(config.SystemPrompt, variables.NewContextWithPools(run.input, snapshot.Outputs, run.chatSnapshot(), run.envVars))
	responseFormat := structuredOutputResponseFormat(config.StructuredOutput)
	resolvedConfig.SystemPrompt = appendStructuredOutputInstruction(resolvedConfig.SystemPrompt, responseFormat)
	response, err := s.agentRunner.ResumeAgent(ctx, agentrundto.ResumeAgentRequest{
		RunID: run.runID, NodeID: node.ID, SessionID: run.sessionID,
		Input: s.inputText(snapshot.Input), HumanInput: humanInput, Config: toAgentConfig(resolvedConfig),
		ToolRuntime: run.toolRuntime, ResponseFormat: responseFormat,
		Messages: fromSnapshotMessages(snapshot.Messages), PendingTool: fromSnapshotToolCall(snapshot.PendingTool),
		Todos:        fromSnapshotTodos(snapshot.Todos),
		OnTextDelta:  s.textDeltaEmitter(ctx, run, node, events),
		OnTextReset:  s.textResetEmitter(ctx, run, node, events),
		OnThinkDelta: s.thinkDeltaEmitter(ctx, run, node, events),
		OnTodoUpdate: s.todoUpdateEmitter(ctx, run, node, events),
	})
	if err != nil {
		s.emitNodeFailure(ctx, run, node, humanInput, err, time.Since(startedAt).Milliseconds(), events)
		return
	}
	if response.Suspended {
		s.suspendRun(ctx, run, node, response.Suspension, response.Invocations,
			snapshot.CompletedNodes, snapshot.SkippedNodes, snapshot.Outputs, snapshot.RouteHandles, events, startedAt)
		return
	}
	output, err := agentNodeOutput(response, config.StructuredOutput, config.EnableTodoList)
	if err != nil {
		s.emitNodeFailure(ctx, run, node, humanInput, err, time.Since(startedAt).Milliseconds(), events)
		return
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: node.ID, NodeType: string(node.Type),
		Status: observabilitymodel.EventStatusCompleted, Timestamp: time.Now().UTC(),
		Input: map[string]any{"resumed": true}, Output: output,
		Process: invocationProcess(response.Invocations), DurationMS: time.Since(startedAt).Milliseconds(),
	})
	if s.snapshotStore != nil {
		if err := s.snapshotStore.Delete(ctx, run.runID); err != nil && s.logger != nil {
			s.logger.Error(ctx, "delete snapshot failed", "run_id", run.runID, "error", err)
		}
	}
	seed := graphState{
		completed: map[string]bool{node.ID: true}, skipped: map[string]bool{},
		outputs: map[string]any{node.ID: output}, routeHandles: map[string]string{},
	}
	for _, id := range snapshot.CompletedNodes {
		seed.completed[id] = true
	}
	for _, id := range snapshot.SkippedNodes {
		seed.skipped[id] = true
	}
	for id, value := range snapshot.Outputs {
		seed.outputs[id] = value
	}
	for id, handle := range snapshot.RouteHandles {
		seed.routeHandles[id] = handle
	}
	s.driveGraph(ctx, run, definition, run.input, events, seed)
}

type graphState struct {
	completed    map[string]bool
	skipped      map[string]bool
	outputs      map[string]any
	routeHandles map[string]string
}

func (s *Service) driveGraph(
	ctx context.Context,
	run graphRun,
	definition *agentdsldto.AgentDefinition,
	input any,
	events chan<- observabilitymodel.Event,
	seed graphState,
) {
	graph, err := newExecutionGraph(definition)
	if err != nil {
		s.emitGraphFailure(ctx, run, input, err, events)
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	pending := make(map[string]bool, len(definition.Nodes))
	completed := cloneBoolMap(seed.completed)
	skipped := cloneBoolMap(seed.skipped)
	failed := map[string]bool{}
	outputs := cloneAnyMap(seed.outputs)
	routeHandles := cloneStringMap(seed.routeHandles)
	errorsByNode := map[string]string{}
	loopIterations := map[string]int{}
	for _, node := range definition.Nodes {
		if !completed[node.ID] && !skipped[node.ID] {
			pending[node.ID] = true
		}
	}

	for len(pending) > 0 {
		ready, newlySkipped := graph.readyNodes(pending, completed, failed, skipped, routeHandles)
		for _, id := range newlySkipped {
			delete(pending, id)
			skipped[id] = true
		}
		if len(ready) == 0 {
			if len(newlySkipped) > 0 {
				continue
			}
			s.emitGraphFailure(ctx, run, input, fmt.Errorf("workflow graph cannot make progress"), events)
			return
		}

		results := s.executeReadyNodes(runCtx, run, ready, graph, input, outputs, errorsByNode, events)
		for _, result := range results {
			delete(pending, result.node.ID)
			if result.suspended {
				s.suspendRun(ctx, run, result.node, result.suspension, result.invocations,
					trueKeys(completed), trueKeys(skipped), outputs, routeHandles, events, result.startedAt)
				cancel()
				return
			}
			if result.ok {
				completed[result.node.ID] = true
				outputs[result.node.ID] = result.output
				if result.routeHandle != "" {
					routeHandles[result.node.ID] = result.routeHandle
				}
				if loop, ok := graph.loopBack[result.node.ID]; ok && result.routeHandle == result.node.IfElseConfig.Loop.ContinueCaseID {
					loopIterations[result.node.ID]++
					if loopIterations[result.node.ID] > loop.maxIterations {
						s.emitGraphFailure(ctx, run, input, fmt.Errorf("loop at node %q exceeded %d iterations", result.node.ID, loop.maxIterations), events)
						return
					}
					for _, id := range loop.resetNodes {
						delete(completed, id)
						delete(skipped, id)
						delete(failed, id)
						delete(errorsByNode, id)
						pending[id] = true
					}
				}
				continue
			}
			failed[result.node.ID] = true
			errorsByNode[result.node.ID] = result.err
			if definition.Execution.FailureStrategy == agentdsldto.FailureStrategyFailFast {
				cancel()
				return
			}
		}
	}
	s.persistChatVars(ctx, run)
}

func (s *Service) executeReadyNodes(
	ctx context.Context,
	run graphRun,
	nodes []agentdsldto.Node,
	graph executionGraph,
	initialInput any,
	outputs map[string]any,
	errorsByNode map[string]string,
	events chan<- observabilitymodel.Event,
) []nodeExecutionResult {
	resultCh := make(chan nodeExecutionResult, len(nodes))
	limit := min(s.maxParallelNodes, len(nodes))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	variableSnapshot := variables.NewContextWithPools(initialInput, outputs, run.chatSnapshot(), run.envVars)
	for _, node := range nodes {
		node := node
		nodeInput := graph.nodeInput(node.ID, initialInput, outputs, errorsByNode)
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			resultCh <- s.executeNode(ctx, run, node, nodeInput, variableSnapshot, events)
		}()
	}
	wg.Wait()
	close(resultCh)
	results := make([]nodeExecutionResult, 0, len(nodes))
	for result := range resultCh {
		results = append(results, result)
	}
	return results
}

func (s *Service) executeNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
	variableContext *variables.Context,
	events chan<- observabilitymodel.Event,
) nodeExecutionResult {
	startedAt := time.Now().UTC()
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: node.ID, NodeType: string(node.Type),
		Status: observabilitymodel.EventStatusStarted, Timestamp: startedAt, Input: input,
	})
	outcome, err := s.runNode(ctx, run, node, input, variableContext, events)
	durationMS := time.Since(startedAt).Milliseconds()
	if err != nil {
		s.emitNodeFailure(ctx, run, node, input, err, durationMS, events)
		return nodeExecutionResult{node: node, err: err.Error()}
	}
	if outcome.suspension != nil {
		return nodeExecutionResult{
			node: node, suspended: true, suspension: outcome.suspension,
			invocations: outcome.invocations, startedAt: startedAt,
		}
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: node.ID, NodeType: string(node.Type),
		Status: observabilitymodel.EventStatusCompleted, Timestamp: time.Now().UTC(),
		Input: input, Output: outcome.output, Process: outcomeProcess(outcome), DurationMS: durationMS,
	})
	return nodeExecutionResult{
		node: node, output: outcome.output, ok: true,
		invocations: outcome.invocations, routeHandle: outcome.routeHandle,
	}
}

type nodeOutcome struct {
	output      any
	process     any
	routeHandle string
	invocations []agentrundto.Invocation
	suspension  *agentrundto.Suspension
}

func (s *Service) runNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
	variableContext *variables.Context,
	events chan<- observabilitymodel.Event,
) (nodeOutcome, error) {
	if err := ctx.Err(); err != nil {
		return nodeOutcome{}, err
	}
	switch node.Type {
	case agentdsldto.NodeTypeTrigger:
		return nodeOutcome{output: input}, nil
	case agentdsldto.NodeTypeEnd:
		return s.runEndNode(node, input, variableContext)
	case agentdsldto.NodeTypeAggregator:
		return s.runAggregatorNode(node, variableContext)
	case agentdsldto.NodeTypeAssigner:
		return s.runAssignerNode(run, node, variableContext)
	case agentdsldto.NodeTypeParamExtr:
		return s.runParameterExtractorNode(ctx, run, node, input, variableContext)
	case agentdsldto.NodeTypeAgent:
		if s.agentRunner == nil {
			return nodeOutcome{}, fmt.Errorf("agent runner is not configured")
		}
		config, err := agentConfig(node)
		if err != nil {
			return nodeOutcome{}, err
		}
		agentInput := s.inputText(input)
		if len(config.InputMappings) > 0 {
			values := make(map[string]any, len(config.InputMappings))
			for _, binding := range config.InputMappings {
				if override, ok := run.overrideInput(binding.Name); ok {
					values[binding.Name] = override
					continue
				}
				if strings.EqualFold(binding.Source, "constant") {
					values[binding.Name] = binding.Value
					continue
				}
				value, resolveErr := variableContext.Resolve(variables.Selector(binding.Selector))
				if resolveErr != nil {
					return nodeOutcome{}, fmt.Errorf("resolve agent input %q: %w", binding.Name, resolveErr)
				}
				values[binding.Name] = value
			}
			encoded, marshalErr := json.Marshal(values)
			if marshalErr != nil {
				return nodeOutcome{}, fmt.Errorf("encode agent inputs: %w", marshalErr)
			}
			agentInput = string(encoded)
		}
		resolvedConfig := *config
		resolvedConfig.SystemPrompt = interpolateSystemPrompt(config.SystemPrompt, variableContext)
		responseFormat := structuredOutputResponseFormat(config.StructuredOutput)
		resolvedConfig.SystemPrompt = appendStructuredOutputInstruction(resolvedConfig.SystemPrompt, responseFormat)
		response, err := s.agentRunner.RunAgent(ctx, agentrundto.RunAgentRequest{
			RunID: run.runID, NodeID: node.ID, SessionID: requestSessionIDFromContext(ctx),
			Input: agentInput, Config: toAgentConfig(resolvedConfig), ResponseFormat: responseFormat,
			ToolRuntime:  run.toolRuntime,
			OnTextDelta:  s.textDeltaEmitter(ctx, run, node, events),
			OnTextReset:  s.textResetEmitter(ctx, run, node, events),
			OnThinkDelta: s.thinkDeltaEmitter(ctx, run, node, events),
			OnTodoUpdate: s.todoUpdateEmitter(ctx, run, node, events),
		})
		if err != nil {
			return nodeOutcome{}, err
		}
		if response.Suspended {
			return nodeOutcome{invocations: response.Invocations, suspension: response.Suspension}, nil
		}
		output, err := agentNodeOutput(response, config.StructuredOutput, config.EnableTodoList)
		if err != nil {
			return nodeOutcome{}, err
		}
		return nodeOutcome{output: output, invocations: response.Invocations}, nil
	case agentdsldto.NodeTypeTool:
		return s.runToolNode(ctx, run, node, input, variableContext)
	case agentdsldto.NodeTypeCode:
		return s.runCodeNode(ctx, run, node, input, variableContext)
	case agentdsldto.NodeTypeIfElse:
		return s.runIfElseNode(node, variableContext)
	case agentdsldto.NodeTypeFor:
		return s.runForNode(ctx, run, node, variableContext, events)
	default:
		return nodeOutcome{}, fmt.Errorf("unsupported node type %q", node.Type)
	}
}

func agentNodeOutput(response *agentrundto.RunAgentResponse, structured agentdsldto.StructuredOutput, enableTodoList bool) (map[string]any, error) {
	// Structured output is additive: PortAI-compatible default fields remain
	// available to downstream nodes on both initial and resumed executions.
	output := map[string]any{"text": response.Text}
	if response.FinishReason != "" {
		output["finish_reason"] = response.FinishReason
	}
	if response.Think != "" {
		output["think"] = response.Think
	}
	if enableTodoList {
		// Always expose the key when the todo list is enabled so downstream
		// selectors (e.g. end node outputs) resolve even if the model never
		// called todo_write.
		todos := make([]any, 0, len(response.Todos))
		for _, todo := range response.Todos {
			todos = append(todos, map[string]any{"title": todo.Title, "status": todo.Status})
		}
		output["todos"] = todos
	}
	if !structured.Enabled {
		return output, nil
	}
	parsed, err := parseExtractorJSON(response.Text)
	if err != nil {
		return nil, fmt.Errorf("agent structured output: model did not return valid JSON matching the schema: %w", err)
	}
	if err := validateOutputValue(parsed, structured.Schema, "structured_output", 0); err != nil {
		return nil, fmt.Errorf("agent structured output: %w", err)
	}
	output["structured_output"] = parsed
	return output, nil
}

func (s *Service) runToolNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	if node.ToolConfig == nil {
		return nodeOutcome{}, fmt.Errorf("tool_config is required")
	}
	if s.skillDispatcher == nil {
		return nodeOutcome{}, fmt.Errorf("skill dispatcher is not configured")
	}
	arguments := map[string]any{}
	if len(node.ToolConfig.Inputs) == 0 {
		if values, ok := input.(map[string]any); ok {
			for name, value := range values {
				arguments[name] = value
			}
		} else {
			arguments["input"] = input
		}
	}
	for _, binding := range node.ToolConfig.Inputs {
		if override, ok := run.overrideInput(binding.Name); ok {
			arguments[binding.Name] = override
			continue
		}
		if strings.EqualFold(binding.Source, "constant") {
			arguments[binding.Name] = binding.Value
			continue
		}
		value, err := variableContext.Resolve(variables.Selector(binding.Selector))
		if err != nil {
			return nodeOutcome{}, fmt.Errorf("resolve tool input %q: %w", binding.Name, err)
		}
		arguments[binding.Name] = value
	}
	timeout := node.ToolConfig.TimeoutMS
	if timeout <= 0 {
		timeout = 30000
	}
	executionContext, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	response, err := s.skillDispatcher.Dispatch(executionContext, skilldto.DispatchRequest{
		AllowedSkillIDs: []string{node.ToolConfig.SkillID},
		Name:            node.ToolConfig.ToolName,
		Arguments:       arguments,
		Runtime:         toSkillRuntime(run.toolRuntime),
	})
	if err != nil {
		return nodeOutcome{}, err
	}
	if response.NeedsHuman {
		return nodeOutcome{}, fmt.Errorf("tool %q requested human input; direct Tool nodes do not support HITL", node.ToolConfig.ToolName)
	}
	output := map[string]any{"content": response.Content}
	if response.Data != nil {
		output["data"] = response.Data
	}
	return nodeOutcome{
		output: output,
		process: map[string]any{
			"skill_id": node.ToolConfig.SkillID, "tool_name": node.ToolConfig.ToolName,
			"arguments": arguments,
		},
	}, nil
}

func (s *Service) runCodeNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	if node.CodeConfig == nil {
		return nodeOutcome{}, fmt.Errorf("code_config is required")
	}
	inputs := make(map[string]any, len(node.CodeConfig.Inputs)+1)
	if len(node.CodeConfig.Inputs) == 0 {
		inputs["input"] = input
	}
	for _, binding := range node.CodeConfig.Inputs {
		if override, ok := run.overrideInput(binding.Name); ok {
			inputs[binding.Name] = override
			continue
		}
		value, err := variableContext.Resolve(variables.Selector(binding.Selector))
		if err != nil {
			return nodeOutcome{}, fmt.Errorf("resolve code input %q: %w", binding.Name, err)
		}
		inputs[binding.Name] = value
	}
	timeout := node.CodeConfig.TimeoutMS
	if timeout <= 0 {
		timeout = 5000
	}
	executionContext, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	result, err := s.codeRunner.Execute(executionContext, workflowcode.Request{
		Language: node.CodeConfig.Language, Source: node.CodeConfig.Code, Inputs: inputs,
	})
	if err != nil {
		return nodeOutcome{}, err
	}
	output := map[string]any{}
	if object, ok := result.Value.(map[string]any); ok {
		output = object
	} else {
		name := node.CodeConfig.ResultVariable
		if name == "" {
			name = "result"
		}
		output[name] = result.Value
	}
	for name, schema := range node.CodeConfig.Outputs {
		value, ok := output[name]
		if !ok {
			return nodeOutcome{}, fmt.Errorf("declared code output %q was not returned", name)
		}
		if err := validateOutputValue(value, schema, name, 0); err != nil {
			return nodeOutcome{}, err
		}
	}
	return nodeOutcome{
		output: output,
		process: map[string]any{
			"language": node.CodeConfig.Language, "inputs": inputs, "stdout": result.Stdout,
		},
	}, nil
}

// runEndNode selects upstream variables into the workflow's final output. With
// no declared outputs it preserves the historical pass-through of the incoming
// value so older drafts keep working.
func (s *Service) runEndNode(
	node agentdsldto.Node,
	input any,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	if node.EndConfig == nil || len(node.EndConfig.Outputs) == 0 {
		return nodeOutcome{output: input}, nil
	}
	output := make(map[string]any, len(node.EndConfig.Outputs))
	for _, mapping := range node.EndConfig.Outputs {
		value, err := variableContext.Resolve(variables.Selector(mapping.Selector))
		if err != nil {
			return nodeOutcome{}, fmt.Errorf("resolve end output %q: %w", mapping.Name, err)
		}
		output[mapping.Name] = value
	}
	return nodeOutcome{output: output}, nil
}

// runAggregatorNode merges mutually exclusive branch outputs: the first selector
// that resolves wins. Selectors on branches that were skipped fail to resolve,
// so only the taken branch contributes a value.
func (s *Service) runAggregatorNode(
	node agentdsldto.Node,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	if node.AggregatorConfig == nil || len(node.AggregatorConfig.Variables) == 0 {
		return nodeOutcome{}, fmt.Errorf("aggregator_config requires at least one variable")
	}
	for _, selector := range node.AggregatorConfig.Variables {
		value, err := variableContext.Resolve(variables.Selector(selector))
		if err != nil {
			continue
		}
		return nodeOutcome{output: map[string]any{"output": value}}, nil
	}
	return nodeOutcome{}, fmt.Errorf("no aggregator variable could be resolved")
}

// runAssignerNode writes resolved values into the run's conversation variable
// pool. Writes are visible to downstream nodes in later waves and flushed to
// storage when the run completes.
func (s *Service) runAssignerNode(
	run graphRun,
	node agentdsldto.Node,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	if node.AssignerConfig == nil || len(node.AssignerConfig.Assignments) == 0 {
		return nodeOutcome{}, fmt.Errorf("assigner_config requires at least one assignment")
	}
	assigned := make(map[string]any, len(node.AssignerConfig.Assignments))
	for _, assignment := range node.AssignerConfig.Assignments {
		value, err := variableContext.Resolve(variables.Selector(assignment.Selector))
		if err != nil {
			return nodeOutcome{}, fmt.Errorf("resolve assignment %q: %w", assignment.Variable, err)
		}
		run.setChatVar(assignment.Variable, value)
		assigned[assignment.Variable] = value
	}
	return nodeOutcome{
		output:  map[string]any{"assigned_count": len(assigned)},
		process: map[string]any{"assigned": assigned},
	}, nil
}

// runParameterExtractorNode prompts an LLM to pull declared parameters out of a
// query and returns each as an output variable plus the reserved __is_success
// (1/0) and __reason markers. Extraction failures degrade gracefully: the node
// still completes with __is_success=0 so downstream if_else can branch.
func (s *Service) runParameterExtractorNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	config := node.ParamExtrConfig
	if config == nil || len(config.Parameters) == 0 {
		return nodeOutcome{}, fmt.Errorf("parameter_extractor_config requires at least one parameter")
	}
	if s.agentRunner == nil {
		return nodeOutcome{}, fmt.Errorf("agent runner is not configured")
	}

	query := s.inputText(input)
	if len(config.QuerySelector) > 0 {
		value, err := variableContext.Resolve(variables.Selector(config.QuerySelector))
		if err != nil {
			return nodeOutcome{}, fmt.Errorf("resolve extractor query: %w", err)
		}
		query = s.inputText(value)
	}

	responseFormat := extractorResponseFormat(config.Parameters)
	prompt := appendStructuredOutputInstruction(buildExtractorPrompt(config), responseFormat)
	response, err := s.agentRunner.RunAgent(ctx, agentrundto.RunAgentRequest{
		RunID: run.runID, NodeID: node.ID, SessionID: "",
		Input: query,
		Config: agentrundto.AgentConfig{
			Provider: config.Provider, ModelID: config.ModelID,
			SystemPrompt: prompt, Temperature: config.Temperature,
		},
		ResponseFormat: responseFormat,
	})
	if err != nil {
		return nodeOutcome{}, err
	}

	output, reason := coerceExtraction(config.Parameters, response.Text)
	output["__is_success"] = 1
	output["__reason"] = ""
	if reason != "" {
		output["__is_success"] = 0
		output["__reason"] = reason
	}
	return nodeOutcome{
		output:  output,
		process: map[string]any{"raw": response.Text, "prompt": prompt},
	}, nil
}

// buildExtractorPrompt renders the extraction instruction and a JSON schema of
// the declared parameters into a system prompt that asks for a JSON object.
func buildExtractorPrompt(config *agentdsldto.ParameterExtractConfig) string {
	var b strings.Builder
	if instruction := strings.TrimSpace(config.Instruction); instruction != "" {
		b.WriteString(instruction)
		b.WriteString("\n\n")
	}
	b.WriteString("Extract the following parameters from the user input and respond with ONLY a JSON object, no prose or code fences.\n")
	b.WriteString("Fields:\n")
	for _, param := range config.Parameters {
		b.WriteString("- ")
		b.WriteString(param.Name)
		b.WriteString(" (")
		b.WriteString(param.Type)
		if param.Required {
			b.WriteString(", required")
		}
		b.WriteString(")")
		if len(param.Enum) > 0 {
			b.WriteString(" one of [")
			b.WriteString(strings.Join(param.Enum, ", "))
			b.WriteString("]")
		}
		if desc := strings.TrimSpace(param.Description); desc != "" {
			b.WriteString(": ")
			b.WriteString(desc)
		}
		b.WriteString("\n")
	}
	b.WriteString("\nIf a value cannot be determined, use an empty string, empty array, or null as appropriate.")
	return b.String()
}

// coerceExtraction parses the model's JSON reply and validates each declared
// parameter. It returns the output map (declared params only) and a non-empty
// reason string when extraction should be marked unsuccessful.
func coerceExtraction(params []agentdsldto.ExtractorParameter, raw string) (map[string]any, string) {
	output := make(map[string]any, len(params)+2)
	parsed, err := parseExtractorJSON(raw)
	if err != nil {
		for _, param := range params {
			output[param.Name] = zeroForType(param.Type)
		}
		return output, "model did not return valid JSON"
	}
	var missing []string
	for _, param := range params {
		value, present := parsed[param.Name]
		if !present || value == nil || value == "" {
			output[param.Name] = zeroForType(param.Type)
			if param.Required {
				missing = append(missing, param.Name)
			}
			continue
		}
		if len(param.Enum) > 0 {
			if text, ok := value.(string); ok && !containsString(param.Enum, text) {
				output[param.Name] = zeroForType(param.Type)
				if param.Required {
					missing = append(missing, param.Name)
				}
				continue
			}
		}
		output[param.Name] = value
	}
	if len(missing) > 0 {
		return output, fmt.Sprintf("missing required parameters: %s", strings.Join(missing, ", "))
	}
	return output, ""
}

// parseExtractorJSON tolerates markdown code fences around the JSON object.
func parseExtractorJSON(raw string) (map[string]any, error) {
	text := strings.TrimSpace(raw)
	if start := strings.Index(text, "{"); start >= 0 {
		if end := strings.LastIndex(text, "}"); end >= start {
			text = text[start : end+1]
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, err
	}
	return parsed, nil
}

func zeroForType(t string) any {
	switch t {
	case "number":
		return float64(0)
	case "boolean":
		return false
	case "array":
		return []any{}
	case "object":
		return map[string]any{}
	default:
		return ""
	}
}

func validateOutputValue(value any, schema agentdsldto.ValueSchema, path string, depth int) error {
	if depth > 32 {
		return fmt.Errorf("output %s exceeds schema depth", path)
	}
	if schema.Type == "" || schema.Type == "any" {
		return nil
	}
	valid := false
	switch schema.Type {
	case "null":
		valid = value == nil
	case "boolean":
		_, valid = value.(bool)
	case "number":
		_, valid = value.(float64)
	case "string":
		_, valid = value.(string)
	case "list":
		items, ok := value.([]any)
		valid = ok
		if ok && schema.Items != nil {
			for index, item := range items {
				if err := validateOutputValue(item, *schema.Items, fmt.Sprintf("%s[%d]", path, index), depth+1); err != nil {
					return err
				}
			}
		}
	case "map":
		object, ok := value.(map[string]any)
		valid = ok
		if ok {
			for name, property := range schema.Properties {
				child, exists := object[name]
				if !exists {
					return fmt.Errorf("output %s.%s is missing", path, name)
				}
				if err := validateOutputValue(child, property, path+"."+name, depth+1); err != nil {
					return err
				}
			}
		}
	}
	if !valid {
		return fmt.Errorf("output %s must be %s, got %T", path, schema.Type, value)
	}
	return nil
}

func (s *Service) runIfElseNode(
	node agentdsldto.Node,
	variableContext *variables.Context,
) (nodeOutcome, error) {
	if node.IfElseConfig == nil {
		return nodeOutcome{}, fmt.Errorf("if_else_config is required")
	}
	selected := node.IfElseConfig.ElseCaseID
	if selected == "" {
		selected = "else"
	}
	matched := false
	caseResults := make([]map[string]any, 0, len(node.IfElseConfig.Cases))
	for _, conditionCase := range node.IfElseConfig.Cases {
		caseMatched, results, err := condition.EvaluateCase(variableContext, conditionCase)
		if err != nil {
			return nodeOutcome{}, fmt.Errorf("evaluate case %q: %w", conditionCase.ID, err)
		}
		caseResults = append(caseResults, map[string]any{
			"case_id": conditionCase.ID, "matched": caseMatched, "conditions": results,
		})
		if caseMatched {
			selected = conditionCase.ID
			matched = true
			break
		}
	}
	output := map[string]any{"result": matched, "selected_case_id": selected}
	return nodeOutcome{output: output, routeHandle: selected, process: map[string]any{"case_results": caseResults}}, nil
}

type iterationResult struct {
	index   int
	output  any
	process any
	err     error
}

func (s *Service) runForNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	variableContext *variables.Context,
	events chan<- observabilitymodel.Event,
) (nodeOutcome, error) {
	if node.ForConfig == nil {
		return nodeOutcome{}, fmt.Errorf("for_config is required")
	}
	iterator, err := variableContext.Resolve(variables.Selector(node.ForConfig.IteratorSelector))
	if err != nil {
		return nodeOutcome{}, fmt.Errorf("resolve iterator: %w", err)
	}
	items, err := normalizeList(iterator)
	if err != nil {
		return nodeOutcome{}, err
	}
	maxIterations := node.ForConfig.MaxIterations
	if maxIterations <= 0 {
		maxIterations = 1000
	}
	if len(items) > maxIterations {
		return nodeOutcome{}, fmt.Errorf("for input has %d items, limit is %d", len(items), maxIterations)
	}
	parallelism := node.ForConfig.Parallelism
	if parallelism <= 0 {
		parallelism = 1
	}
	parallelism = min(parallelism, max(1, len(items)))
	loopContext, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]iterationResult, len(items))
	sem := make(chan struct{}, parallelism)
	var wg sync.WaitGroup
	var firstErr error
	var firstErrOnce sync.Once
	for index, item := range items {
		index, item := index, item
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-loopContext.Done():
				results[index] = iterationResult{index: index, err: loopContext.Err()}
				return
			}
			defer func() { <-sem }()
			value, process, iterationErr := s.executeForIteration(
				loopContext, run, node, item, index, variableContext, events,
			)
			results[index] = iterationResult{index: index, output: value, process: process, err: iterationErr}
			if iterationErr != nil && node.ForConfig.ErrorMode == forErrorTerminated {
				firstErrOnce.Do(func() {
					firstErr = fmt.Errorf("iteration %d: %w", index, iterationErr)
					cancel()
				})
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nodeOutcome{}, firstErr
	}

	collected := make([]any, 0, len(results))
	errorsByIndex := map[string]string{}
	iterationProcess := make([]map[string]any, 0, len(results))
	for _, result := range results {
		entry := map[string]any{"index": result.index, "output": result.output, "process": result.process}
		if result.err != nil {
			errorsByIndex[fmt.Sprint(result.index)] = result.err.Error()
			entry["error"] = result.err.Error()
			if node.ForConfig.ErrorMode == forErrorContinue {
				collected = append(collected, nil)
			}
		} else {
			collected = append(collected, result.output)
		}
		iterationProcess = append(iterationProcess, entry)
	}
	output := map[string]any{
		"items": collected, "count": len(items), "successful_count": len(items) - len(errorsByIndex),
		"errors": errorsByIndex,
	}
	return nodeOutcome{output: output, process: map[string]any{
		"parallelism": parallelism, "error_mode": node.ForConfig.ErrorMode, "iterations": iterationProcess,
	}}, nil
}

func (s *Service) executeForIteration(
	ctx context.Context,
	run graphRun,
	forNode agentdsldto.Node,
	item any,
	index int,
	outerContext *variables.Context,
	events chan<- observabilitymodel.Event,
) (any, any, error) {
	config := forNode.ForConfig
	graph, err := newExecutionGraph(&agentdsldto.AgentDefinition{Nodes: config.Body.Nodes, Edges: config.Body.Edges})
	if err != nil {
		return nil, nil, err
	}
	itemVariable := config.ItemVariable
	if itemVariable == "" {
		itemVariable = "item"
	}
	indexVariable := config.IndexVariable
	if indexVariable == "" {
		indexVariable = "index"
	}
	iterationContext := outerContext.WithNamespace(forNode.ID, map[string]any{
		itemVariable: item, indexVariable: index,
	})
	pending := map[string]bool{}
	completed := map[string]bool{}
	failed := map[string]bool{}
	skipped := map[string]bool{}
	routes := map[string]string{}
	outputs := map[string]any{}
	errorsByNode := map[string]string{}
	process := []map[string]any{}
	for _, bodyNode := range config.Body.Nodes {
		pending[bodyNode.ID] = true
	}
	for len(pending) > 0 {
		ready, newlySkipped := graph.readyNodes(pending, completed, failed, skipped, routes)
		for _, id := range newlySkipped {
			delete(pending, id)
			skipped[id] = true
		}
		if len(ready) == 0 {
			if len(newlySkipped) > 0 {
				continue
			}
			return nil, process, fmt.Errorf("for body cannot make progress")
		}
		for _, bodyNode := range ready {
			delete(pending, bodyNode.ID)
			nodeInput := graph.nodeInput(bodyNode.ID, item, outputs, errorsByNode)
			startedAt := time.Now()
			outcome, runErr := s.runNode(ctx, run, bodyNode, nodeInput, iterationContext, events)
			entry := map[string]any{
				"node_id": bodyNode.ID, "node_type": bodyNode.Type, "input": nodeInput,
				"duration_ms": time.Since(startedAt).Milliseconds(),
			}
			if runErr != nil {
				entry["error"] = runErr.Error()
				process = append(process, entry)
				return nil, process, runErr
			}
			if outcome.suspension != nil {
				return nil, process, fmt.Errorf("hitl suspension is not supported inside a for body")
			}
			entry["output"] = outcome.output
			entry["process"] = outcomeProcess(outcome)
			process = append(process, entry)
			completed[bodyNode.ID] = true
			outputs[bodyNode.ID] = outcome.output
			iterationContext = iterationContext.WithNamespace(bodyNode.ID, outcome.output)
			if outcome.routeHandle != "" {
				routes[bodyNode.ID] = outcome.routeHandle
			}
		}
	}
	value, err := iterationContext.Resolve(variables.Selector(config.OutputSelector))
	if err != nil {
		return nil, process, fmt.Errorf("resolve iteration output: %w", err)
	}
	return value, process, nil
}

func normalizeList(value any) ([]any, error) {
	if items, ok := value.([]any); ok {
		return items, nil
	}
	typeOf := reflect.TypeOf(value)
	if typeOf == nil || (typeOf.Kind() != reflect.Slice && typeOf.Kind() != reflect.Array) {
		return nil, fmt.Errorf("for iterator must be a list, got %T", value)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("normalize iterator: %w", err)
	}
	var result []any
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("normalize iterator: %w", err)
	}
	return result, nil
}

func (s *Service) suspendRun(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	suspension *agentrundto.Suspension,
	invocations []agentrundto.Invocation,
	completedNodes []string,
	skippedNodes []string,
	outputs map[string]any,
	routeHandles map[string]string,
	events chan<- observabilitymodel.Event,
	startedAt time.Time,
) {
	if suspension == nil {
		return
	}
	snapshot := agentrunmodel.RunSnapshot{
		RunID: run.runID, AgentID: run.agentID, DefinitionRecordID: run.definitionRecordID,
		DefinitionSource: run.definitionSource, SessionID: run.sessionID,
		State: agentrunmodel.RunStateWaitingHuman, SuspendedNode: node.ID, Input: run.input,
		HumanPrompt: suspension.HumanPrompt, HumanOptions: toSnapshotHumanOptions(suspension.HumanOptions), Messages: toSnapshotMessages(suspension.Messages),
		PendingTool: toSnapshotToolCall(suspension.PendingTool), Todos: toSnapshotTodos(suspension.Todos), CompletedNodes: completedNodes,
		SkippedNodes: skippedNodes, Outputs: cloneAnyMap(outputs), RouteHandles: cloneStringMap(routeHandles),
		CreatedAt: time.Now().UTC(),
	}
	if s.snapshotStore != nil {
		if err := s.snapshotStore.Save(ctx, snapshot); err != nil && s.logger != nil {
			s.logger.Error(ctx, "save snapshot failed", "run_id", run.runID, "error", err)
		}
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: node.ID, NodeType: string(node.Type),
		Status: observabilitymodel.EventStatusWaitingHuman, Timestamp: time.Now().UTC(),
		Output:  map[string]any{"human_prompt": suspension.HumanPrompt, "options": suspension.HumanOptions},
		Process: invocationProcess(invocations), DurationMS: time.Since(startedAt).Milliseconds(),
	})
}

func (s *Service) emitNodeFailure(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
	err error,
	durationMS int64,
	events chan<- observabilitymodel.Event,
) {
	if s.logger != nil {
		s.logger.Error(ctx, "node execution failed", "run_id", run.runID, "node_id", node.ID, "error", err)
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: node.ID, NodeType: string(node.Type),
		Status: observabilitymodel.EventStatusFailed, Timestamp: time.Now().UTC(),
		Input: input, Error: err.Error(), DurationMS: durationMS,
	})
}

func agentConfig(node agentdsldto.Node) (*agentdsldto.AgentConfig, error) {
	if node.AgentConfig != nil {
		return node.AgentConfig, nil
	}
	if node.LegacyConfig != nil {
		return node.LegacyConfig, nil
	}
	return nil, fmt.Errorf("node %q agent_config is required", node.ID)
}

// systemPromptPlaceholderPattern matches the portai-compatible {{#node.field#}}
// reference syntax: a namespace/node id followed by dot-separated field path.
var systemPromptPlaceholderPattern = regexp.MustCompile(`\{\{#([a-zA-Z0-9_]{1,50}(?:\.[a-zA-Z_][a-zA-Z0-9_]{0,29}){0,10})#\}\}`)

// interpolateSystemPrompt substitutes {{#selector.path#}} placeholders in an
// agent's system prompt with values resolved from the run's variable
// context. Placeholders that fail to resolve are left untouched so authors
// can see which reference is broken instead of silently losing the prompt.
func interpolateSystemPrompt(prompt string, variableContext *variables.Context) string {
	if prompt == "" || variableContext == nil || !strings.Contains(prompt, "{{") {
		return prompt
	}
	return systemPromptPlaceholderPattern.ReplaceAllStringFunc(prompt, func(match string) string {
		selector := variables.Selector(strings.Split(systemPromptPlaceholderPattern.FindStringSubmatch(match)[1], "."))
		value, err := variableContext.Resolve(selector)
		if err != nil {
			return match
		}
		return stringifyVariable(value)
	})
}

func stringifyVariable(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

func toAgentConfig(config agentdsldto.AgentConfig) agentrundto.AgentConfig {
	return agentrundto.AgentConfig{
		Provider: config.Provider, ModelID: config.ModelID, SystemPrompt: config.SystemPrompt,
		Temperature: config.Temperature, Parameters: cloneParameters(config.Parameters), SkillIDs: append([]string(nil), config.SkillIDs...),
		MCPServerIDs:     append([]string(nil), config.MCPServerIDs...),
		MCPToolWhitelist: append([]string(nil), config.MCPToolWhitelist...), HITL: config.HITL,
		MemoryEnabled: config.MemoryConfig.Enabled, MemoryConfigured: config.MemoryConfig.Configured, MemoryWindowSize: config.MemoryConfig.WindowSize,
		RetryEnabled: config.RetryConfig.Enabled, MaxRetries: config.RetryConfig.MaxRetries,
		RetryIntervalMS: config.RetryConfig.RetryIntervalMS, MaxToolRounds: config.MaxToolRounds,
		EnableTodoList: config.EnableTodoList,
	}
}

// ontologyToolRuntime resolves the legacy skill-based ontology artifacts for
// local tool handlers.
//
// Deprecated: the standalone ontology service path injects OntologyBinding
// into MCP tool arguments instead; this function and its dependencies are
// removed in Phase 5 once the MCP path is proven end to end.
func (s *Service) ontologyToolRuntime(
	ctx context.Context,
	agentID string,
	sessionID string,
	definition *agentdsldto.AgentDefinition,
) (agentrundto.ToolRuntimeContext, error) {
	runtime := agentrundto.ToolRuntimeContext{AgentID: agentID, SessionID: sessionID}
	if definition == nil {
		return runtime, nil
	}
	if definition.SemanticBundleRef != nil {
		runtime.SemanticBundleID = definition.SemanticBundleRef.BundleID
		runtime.SemanticBundleVersion = definition.SemanticBundleRef.Version
	}
	if definition.OntologyBinding != nil {
		runtime.OntologyBinding = &agentrundto.OntologyBinding{
			OntologyID: definition.OntologyBinding.OntologyID,
			Version:    definition.OntologyBinding.Version,
			MappingIDs: append([]string(nil), definition.OntologyBinding.MappingIDs...),
		}
	}
	if definition.FundaryPipeline != nil {
		if s.fundaryCatalogs == nil {
			return runtime, fmt.Errorf("Fundary catalog client is not configured")
		}
		response, err := s.fundaryCatalogs.GetCapabilityCatalog(
			ctx, definition.FundaryPipeline.PipelineID, true,
		)
		if err != nil {
			return runtime, fmt.Errorf(
				"resolve fundary_pipeline %q: %w",
				definition.FundaryPipeline.PipelineID, err,
			)
		}
		if response.PipelineID != "" && response.PipelineID != definition.FundaryPipeline.PipelineID {
			return runtime, fmt.Errorf(
				"resolve fundary_pipeline %q: response pipeline ID is %q",
				definition.FundaryPipeline.PipelineID, response.PipelineID,
			)
		}
		if definition.FundaryPipeline.SchemaID != "" &&
			response.SchemaID != definition.FundaryPipeline.SchemaID {
			return runtime, fmt.Errorf(
				"resolve fundary_pipeline %q: response schema ID is %q, want %q",
				definition.FundaryPipeline.PipelineID,
				response.SchemaID,
				definition.FundaryPipeline.SchemaID,
			)
		}
		var catalog ontologymodel.CapabilityCatalog
		if err := json.Unmarshal(response.CatalogJSON, &catalog); err != nil {
			return runtime, fmt.Errorf(
				"decode fundary_pipeline %q capability catalog: %w",
				definition.FundaryPipeline.PipelineID, err,
			)
		}
		if strings.TrimSpace(catalog.SchemaVersion) == "" {
			return runtime, fmt.Errorf(
				"decode fundary_pipeline %q capability catalog: schema_version is required",
				definition.FundaryPipeline.PipelineID,
			)
		}
		runtime.Capabilities = &catalog
		runtime.SemanticBundleID = definition.FundaryPipeline.PipelineID
		runtime.SemanticBundleVersion = response.CompilerVersion
		if s.logger != nil {
			s.logger.Info(
				ctx,
				"loaded Fundary capability catalog",
				"pipeline_id", definition.FundaryPipeline.PipelineID,
				"schema_id", response.SchemaID,
				"compiler_version", response.CompilerVersion,
				"capability_count", response.CapabilityCount,
				"term_count", response.TermCount,
				"query_path_count", response.QueryPathCount,
			)
		}
		return runtime, nil
	}
	if definition.OntologyRef != nil {
		if s.ontologyArtifacts == nil {
			return runtime, fmt.Errorf("ontology artifact store is not configured")
		}
		bundle, err := s.ontologyArtifacts.GetArtifacts(
			ctx, definition.OntologyRef.Namespace, definition.OntologyRef.OntologyID, definition.OntologyRef.Version,
		)
		if err != nil {
			return runtime, fmt.Errorf(
				"resolve ontology_ref %s/%s@%s: %w (inline ontology_file/mapping_file fallback is no longer supported; all artifacts must go through ingest+compilation)",
				definition.OntologyRef.Namespace, definition.OntologyRef.OntologyID, definition.OntologyRef.Version, err,
			)
		}
		runtime.Ontology = &agentrundto.OntologyDocument{
			FileName: bundle.Ontology.FileName, Content: bundle.Ontology.Content, SHA256: bundle.Ontology.SHA256,
		}
		runtime.Mapping = &agentrundto.OntologyDocument{
			FileName: bundle.Mapping.FileName, Content: bundle.Mapping.Content, SHA256: bundle.Mapping.SHA256,
		}
		runtime.Capabilities = ruleengine.EnhanceCatalog(ctx, bundle.Capabilities, s.ruleRepo)
	}
	return runtime, nil
}

func toSkillRuntime(runtime agentrundto.ToolRuntimeContext) skilldto.RuntimeContext {
	result := skilldto.RuntimeContext{
		AgentID: runtime.AgentID, SessionID: runtime.SessionID,
		SemanticBundleID: runtime.SemanticBundleID, SemanticBundleVersion: runtime.SemanticBundleVersion,
		Capabilities: runtime.Capabilities,
	}
	if runtime.Ontology != nil {
		result.Ontology = &skilldto.OntologyDocument{
			FileName: runtime.Ontology.FileName, Content: runtime.Ontology.Content, SHA256: runtime.Ontology.SHA256,
		}
	}
	if runtime.Mapping != nil {
		result.Mapping = &skilldto.OntologyDocument{
			FileName: runtime.Mapping.FileName, Content: runtime.Mapping.Content, SHA256: runtime.Mapping.SHA256,
		}
	}
	return result
}

func cloneParameters(values map[string]float64) map[string]float64 {
	if len(values) == 0 {
		return nil
	}
	result := make(map[string]float64, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func outcomeProcess(outcome nodeOutcome) any {
	if outcome.process == nil {
		return invocationProcess(outcome.invocations)
	}
	if len(outcome.invocations) == 0 {
		return outcome.process
	}
	return map[string]any{"details": outcome.process, "invocations": outcome.invocations}
}

func invocationProcess(invocations []agentrundto.Invocation) any {
	if len(invocations) == 0 {
		return nil
	}
	return invocations
}

func (s *Service) emitGraphFailure(
	ctx context.Context,
	run graphRun,
	input any,
	err error,
	events chan<- observabilitymodel.Event,
) {
	if s.logger != nil {
		s.logger.Error(ctx, "workflow graph failed", "run_id", run.runID, "error", err)
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID: run.runID, AgentID: run.agentID, NodeID: "workflow", NodeType: "workflow",
		Status: observabilitymodel.EventStatusFailed, Timestamp: time.Now().UTC(), Input: input, Error: err.Error(),
	})
}

func (s *Service) emitEvent(ctx context.Context, events chan<- observabilitymodel.Event, event observabilitymodel.Event) {
	if s.eventSink != nil {
		if err := s.eventSink.RecordEvent(ctx, event); err != nil && s.logger != nil {
			s.logger.Error(ctx, "record trace event failed", "run_id", event.RunID, "node_id", event.NodeID, "error", err)
		}
	}
	select {
	case events <- event:
	case <-ctx.Done():
	}
}

// textDeltaEmitter converts provider fragments into transient workflow events.
// Delta events are intentionally not written to the observability store: the
// completed node event remains the durable source of the full output.
func (s *Service) textDeltaEmitter(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	events chan<- observabilitymodel.Event,
) agentrundto.TextDeltaHandler {
	return func(delta string) {
		if delta == "" {
			return
		}
		event := observabilitymodel.Event{
			Type: "text_delta", RunID: run.runID, AgentID: run.agentID,
			NodeID: node.ID, NodeType: string(node.Type),
			Status: observabilitymodel.EventStatusStreaming, Timestamp: time.Now().UTC(), Delta: delta,
		}
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
}

func (s *Service) textResetEmitter(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	events chan<- observabilitymodel.Event,
) agentrundto.TextResetHandler {
	return func() {
		event := observabilitymodel.Event{
			Type: "text_reset", RunID: run.runID, AgentID: run.agentID,
			NodeID: node.ID, NodeType: string(node.Type),
			Status: observabilitymodel.EventStatusStreaming, Timestamp: time.Now().UTC(),
		}
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
}

// thinkDeltaEmitter converts provider reasoning fragments into transient
// workflow events. Like text deltas, they are intentionally not written to
// the observability store: the completed node event keeps the durable think
// output.
func (s *Service) thinkDeltaEmitter(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	events chan<- observabilitymodel.Event,
) agentrundto.ThinkDeltaHandler {
	return func(delta string) {
		if delta == "" {
			return
		}
		event := observabilitymodel.Event{
			Type: "think_delta", RunID: run.runID, AgentID: run.agentID,
			NodeID: node.ID, NodeType: string(node.Type),
			Status: observabilitymodel.EventStatusStreaming, Timestamp: time.Now().UTC(), Delta: delta,
		}
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
}

// todoUpdateEmitter converts todo_write snapshots into transient workflow
// events. Like text deltas, they are intentionally not written to the
// observability store: the completed node event's output carries the durable
// final checklist.
func (s *Service) todoUpdateEmitter(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	events chan<- observabilitymodel.Event,
) agentrundto.TodoUpdateHandler {
	return func(todos []agentrundto.TodoItem) {
		event := observabilitymodel.Event{
			Type: "todo_update", RunID: run.runID, AgentID: run.agentID,
			NodeID: node.ID, NodeType: string(node.Type),
			Status: observabilitymodel.EventStatusStreaming, Timestamp: time.Now().UTC(),
			Todos: append([]agentrundto.TodoItem(nil), todos...),
		}
		select {
		case events <- event:
		case <-ctx.Done():
		}
	}
}

type nodeExecutionResult struct {
	node        agentdsldto.Node
	output      any
	invocations []agentrundto.Invocation
	routeHandle string
	ok          bool
	err         string
	suspended   bool
	suspension  *agentrundto.Suspension
	startedAt   time.Time
}

func trueKeys(values map[string]bool) []string {
	result := make([]string, 0, len(values))
	for key, value := range values {
		if value {
			result = append(result, key)
		}
	}
	return result
}

func cloneBoolMap(values map[string]bool) map[string]bool {
	result := map[string]bool{}
	for key, value := range values {
		result[key] = value
	}
	return result
}

func cloneAnyMap(values map[string]any) map[string]any {
	result := map[string]any{}
	for key, value := range values {
		result[key] = value
	}
	return result
}

func cloneStringMap(values map[string]string) map[string]string {
	result := map[string]string{}
	for key, value := range values {
		result[key] = value
	}
	return result
}

func toSnapshotMessages(messages []agentrundto.Message) []agentrunmodel.SnapshotMessage {
	result := make([]agentrunmodel.SnapshotMessage, 0, len(messages))
	for _, message := range messages {
		result = append(result, agentrunmodel.SnapshotMessage{
			Role: message.Role, Content: message.Content, ReasoningContent: message.ReasoningContent,
			ToolCallID: message.ToolCallID, ToolName: message.ToolName, ToolArguments: message.ToolArguments,
		})
	}
	return result
}

func fromSnapshotMessages(messages []agentrunmodel.SnapshotMessage) []agentrundto.Message {
	result := make([]agentrundto.Message, 0, len(messages))
	for _, message := range messages {
		result = append(result, agentrundto.Message{
			Role: message.Role, Content: message.Content, ReasoningContent: message.ReasoningContent,
			ToolCallID: message.ToolCallID, ToolName: message.ToolName, ToolArguments: message.ToolArguments,
		})
	}
	return result
}

func toSnapshotHumanOptions(options []agentrundto.HumanOption) []agentrunmodel.HumanOption {
	if len(options) == 0 {
		return nil
	}
	result := make([]agentrunmodel.HumanOption, 0, len(options))
	for _, option := range options {
		result = append(result, agentrunmodel.HumanOption{
			ID: option.ID, Label: option.Label, Value: option.Value, AllowTextInput: option.AllowTextInput,
		})
	}
	return result
}

func toSnapshotToolCall(toolCall agentrundto.ToolCall) agentrunmodel.SnapshotToolCall {
	return agentrunmodel.SnapshotToolCall{ID: toolCall.ID, Name: toolCall.Name, Arguments: toolCall.Arguments}
}

func fromSnapshotToolCall(toolCall agentrunmodel.SnapshotToolCall) agentrundto.ToolCall {
	return agentrundto.ToolCall{ID: toolCall.ID, Name: toolCall.Name, Arguments: toolCall.Arguments}
}

func toSnapshotTodos(todos []agentrundto.TodoItem) []agentrunmodel.SnapshotTodoItem {
	if len(todos) == 0 {
		return nil
	}
	result := make([]agentrunmodel.SnapshotTodoItem, 0, len(todos))
	for _, todo := range todos {
		result = append(result, agentrunmodel.SnapshotTodoItem{Title: todo.Title, Status: todo.Status})
	}
	return result
}

func fromSnapshotTodos(todos []agentrunmodel.SnapshotTodoItem) []agentrundto.TodoItem {
	if len(todos) == 0 {
		return nil
	}
	result := make([]agentrundto.TodoItem, 0, len(todos))
	for _, todo := range todos {
		result = append(result, agentrundto.TodoItem{Title: todo.Title, Status: todo.Status})
	}
	return result
}

type executionGraph struct {
	nodes        []agentdsldto.Node
	nodeByID     map[string]agentdsldto.Node
	incoming     map[string][]agentdsldto.Edge
	outgoing     map[string][]agentdsldto.Edge
	predecessors map[string][]string
	loopBack     map[string]loopBackEdge
}

type loopBackEdge struct {
	source, target string
	maxIterations  int
	resetNodes     []string
}

func newExecutionGraph(definition *agentdsldto.AgentDefinition) (executionGraph, error) {
	graph := executionGraph{
		nodes: definition.Nodes, nodeByID: map[string]agentdsldto.Node{},
		incoming: map[string][]agentdsldto.Edge{}, outgoing: map[string][]agentdsldto.Edge{},
		predecessors: map[string][]string{}, loopBack: map[string]loopBackEdge{},
	}
	for _, node := range definition.Nodes {
		graph.nodeByID[node.ID] = node
	}
	for _, edge := range definition.Edges {
		if _, ok := graph.nodeByID[edge.From]; !ok {
			return executionGraph{}, fmt.Errorf("edge from node %q not found", edge.From)
		}
		if _, ok := graph.nodeByID[edge.To]; !ok {
			return executionGraph{}, fmt.Errorf("edge to node %q not found", edge.To)
		}
		if graph.isLoopBackEdge(edge) {
			graph.loopBack[edge.From] = loopBackEdge{source: edge.From, target: edge.To, maxIterations: graph.nodeByID[edge.From].IfElseConfig.Loop.MaxIterations}
			continue
		}
		graph.outgoing[edge.From] = append(graph.outgoing[edge.From], edge)
		graph.incoming[edge.To] = append(graph.incoming[edge.To], edge)
		graph.predecessors[edge.To] = append(graph.predecessors[edge.To], edge.From)
	}
	if err := graph.validateAcyclic(); err != nil {
		return executionGraph{}, err
	}
	for source, loop := range graph.loopBack {
		reset := graph.loopResetNodes(loop.target, source)
		if len(reset) == 0 {
			return executionGraph{}, fmt.Errorf("loop back edge %q -> %q has no forward path", source, loop.target)
		}
		graph.loopBack[source] = loopBackEdge{source: source, target: loop.target, maxIterations: loop.maxIterations, resetNodes: reset}
	}
	return graph, nil
}

func (g executionGraph) isLoopBackEdge(edge agentdsldto.Edge) bool {
	node := g.nodeByID[edge.From]
	return node.Type == agentdsldto.NodeTypeIfElse && node.IfElseConfig != nil && node.IfElseConfig.Loop.Enabled && edge.SourceHandle == node.IfElseConfig.Loop.ContinueCaseID
}

func (g executionGraph) loopResetNodes(start, end string) []string {
	forward := g.reachable(start, g.outgoing)
	reverse := map[string][]agentdsldto.Edge{}
	for from, edges := range g.outgoing {
		for _, edge := range edges {
			reverse[edge.To] = append(reverse[edge.To], agentdsldto.Edge{From: edge.To, To: from})
		}
	}
	backward := g.reachable(end, reverse)
	result := []string{}
	for id := range forward {
		if backward[id] {
			result = append(result, id)
		}
	}
	if !containsString(result, start) || !containsString(result, end) {
		return nil
	}
	for id := range g.reachable(end, g.outgoing) {
		if !containsString(result, id) {
			result = append(result, id)
		}
	}
	return result
}

func (g executionGraph) reachable(start string, adjacency map[string][]agentdsldto.Edge) map[string]bool {
	seen := map[string]bool{start: true}
	queue := []string{start}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, edge := range adjacency[id] {
			if !seen[edge.To] {
				seen[edge.To] = true
				queue = append(queue, edge.To)
			}
		}
	}
	return seen
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

// readyNodes returns runnable nodes plus nodes proven unreachable by branch routing.
func (g executionGraph) readyNodes(
	pending, completed, failed, skipped map[string]bool,
	routeHandles map[string]string,
) ([]agentdsldto.Node, []string) {
	ready := []agentdsldto.Node{}
	unreachable := []string{}
	for _, node := range g.nodes {
		if !pending[node.ID] {
			continue
		}
		edges := g.incoming[node.ID]
		if len(edges) == 0 {
			ready = append(ready, node)
			continue
		}
		allKnown := true
		anyActive := false
		for _, edge := range edges {
			known, active := edgeState(edge, completed, failed, skipped, routeHandles)
			if !known {
				allKnown = false
				break
			}
			anyActive = anyActive || active
		}
		if !allKnown {
			continue
		}
		if anyActive {
			ready = append(ready, node)
		} else {
			unreachable = append(unreachable, node.ID)
		}
	}
	return ready, unreachable
}

func edgeState(
	edge agentdsldto.Edge,
	completed, failed, skipped map[string]bool,
	routeHandles map[string]string,
) (known bool, active bool) {
	if skipped[edge.From] {
		return true, false
	}
	if !completed[edge.From] && !failed[edge.From] {
		return false, false
	}
	if edge.SourceHandle == "" {
		return true, true
	}
	if failed[edge.From] {
		return true, false
	}
	return true, routeHandles[edge.From] == edge.SourceHandle
}

func (g executionGraph) nodeInput(nodeID string, initialInput any, outputs map[string]any, errorsByNode map[string]string) any {
	predecessors := g.predecessors[nodeID]
	if len(predecessors) == 0 {
		return initialInput
	}
	if len(predecessors) == 1 {
		predecessorID := predecessors[0]
		if errText, failed := errorsByNode[predecessorID]; failed {
			return map[string]any{"outputs": map[string]any{}, "errors": map[string]string{predecessorID: errText}}
		}
		return outputs[predecessorID]
	}
	branchOutputs := map[string]any{}
	branchErrors := map[string]string{}
	for _, predecessorID := range predecessors {
		if value, ok := outputs[predecessorID]; ok {
			branchOutputs[predecessorID] = value
		}
		if value, ok := errorsByNode[predecessorID]; ok {
			branchErrors[predecessorID] = value
		}
	}
	return map[string]any{"outputs": branchOutputs, "errors": branchErrors}
}

func (g executionGraph) validateAcyclic() error {
	indegree := map[string]int{}
	for _, node := range g.nodes {
		indegree[node.ID] = len(g.incoming[node.ID])
	}
	queue := []string{}
	for _, node := range g.nodes {
		if indegree[node.ID] == 0 {
			queue = append(queue, node.ID)
		}
	}
	visited := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		visited++
		for _, edge := range g.outgoing[id] {
			indegree[edge.To]--
			if indegree[edge.To] == 0 {
				queue = append(queue, edge.To)
			}
		}
	}
	if visited != len(g.nodes) {
		return fmt.Errorf("workflow contains a cycle")
	}
	return nil
}

type sessionIDContextKey struct{}

func withSessionID(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionIDContextKey{}, sessionID)
}

func requestSessionIDFromContext(ctx context.Context) string {
	value, _ := ctx.Value(sessionIDContextKey{}).(string)
	return value
}

func ensureRunScope(ctx context.Context, runID, agentID, sessionID string) context.Context {
	if scope, ok := tenancy.RunScopeFromContext(ctx); ok {
		scope.RunID = runID
		scope.AgentUID = agentID
		scope.SessionID = sessionID
		return tenancy.ContextWithRunScope(ctx, scope)
	}
	access, err := tenancy.RequireUser(ctx)
	if err != nil || access.Role == tenancy.RolePlatformAdmin {
		return ctx
	}
	conversationID := strings.TrimSpace(sessionID)
	if conversationID == "" {
		conversationID = runID
	}
	return tenancy.ContextWithRunScope(ctx, tenancy.RunScope{
		OrganizationID:   access.OrganizationID,
		UserID:           access.UserID,
		ConversationType: tenancy.ConversationTypeWorkflow,
		ConversationID:   conversationID,
		SessionID:        strings.TrimSpace(sessionID),
		RunID:            runID,
		AgentUID:         agentID,
	})
}

func (s *Service) findNode(definition *agentdsldto.AgentDefinition, nodeID string) (agentdsldto.Node, error) {
	for _, node := range definition.Nodes {
		if node.ID == nodeID {
			return node, nil
		}
	}
	return agentdsldto.Node{}, fmt.Errorf("node %q not found", nodeID)
}

func (s *Service) inputText(input any) string {
	if input == nil {
		return ""
	}
	if value, ok := input.(string); ok {
		return value
	}
	data, err := json.Marshal(input)
	if err != nil {
		return fmt.Sprint(input)
	}
	return string(data)
}

func (s *Service) newRunID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("create run id: %w", err)
	}
	return "run_" + hex.EncodeToString(buffer), nil
}
