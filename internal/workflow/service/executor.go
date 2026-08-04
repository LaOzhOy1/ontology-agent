// Package service executes workflow graphs.
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	agentdsldto "ontofly/internal/agentdsl/dto"
	agentrundto "ontofly/internal/agentrun/dto"
	agentrunmodel "ontofly/internal/agentrun/model"
	observabilitymodel "ontofly/internal/observability/model"
	workflowdto "ontofly/internal/workflow/dto"
	"ontofly/pkg/logger"
)

// DSLReader provides validated workflow definitions.
type DSLReader interface {
	GetDefinition(ctx context.Context, agentID string) (*agentdsldto.AgentDefinition, error)
}

// AgentRunner executes one agent node and resumes suspended ones.
type AgentRunner interface {
	RunAgent(ctx context.Context, request agentrundto.RunAgentRequest) (*agentrundto.RunAgentResponse, error)
	ResumeAgent(ctx context.Context, request agentrundto.ResumeAgentRequest) (*agentrundto.RunAgentResponse, error)
}

// EventSink records workflow execution events.
type EventSink interface {
	RecordEvent(ctx context.Context, event observabilitymodel.Event) error
}

// SnapshotStore persists HITL run snapshots for suspend/resume.
type SnapshotStore interface {
	Save(ctx context.Context, snapshot agentrunmodel.RunSnapshot) error
	Get(ctx context.Context, runID string) (*agentrunmodel.RunSnapshot, error)
	Delete(ctx context.Context, runID string) error
}

// Service coordinates workflow execution.
type Service struct {
	dslReader        DSLReader
	agentRunner      AgentRunner
	logger           *logger.Logger
	maxParallelNodes int
	eventSink        EventSink
	snapshotStore    SnapshotStore
}

// New creates a workflow execution service.
func New(dslReader DSLReader, agentRunner AgentRunner, log *logger.Logger) *Service {
	return NewWithConfig(dslReader, agentRunner, log, 4)
}

// NewWithConfig creates a workflow execution service with runtime limits.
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
	service := &Service{
		dslReader:        dslReader,
		agentRunner:      agentRunner,
		logger:           log,
		maxParallelNodes: maxParallelNodes,
	}
	if len(eventSink) > 0 {
		service.eventSink = eventSink[0]
	}
	return service
}

// WithSnapshotStore attaches the HITL snapshot store used by suspend/resume.
func (s *Service) WithSnapshotStore(store SnapshotStore) *Service {
	s.snapshotStore = store
	return s
}

// Run executes the configured workflow graph.
func (s *Service) Run(
	ctx context.Context,
	agentID string,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	definition, err := s.dslReader.GetDefinition(ctx, agentID)
	if err != nil {
		return nil, err
	}
	runID, err := s.newRunID()
	if err != nil {
		return nil, err
	}

	events := make(chan observabilitymodel.Event)
	ctx = withSessionID(ctx, request.SessionID)
	run := graphRun{
		runID:     runID,
		agentID:   agentID,
		sessionID: request.SessionID,
		input:     s.inputText(request.Input),
	}
	go s.executeGraph(ctx, run, definition, request.Input, events)
	return events, nil
}

// Resume continues a suspended (waiting_human) run after human input arrives.
func (s *Service) Resume(
	ctx context.Context,
	runID string,
	humanInput string,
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
	definition, err := s.dslReader.GetDefinition(ctx, snapshot.AgentID)
	if err != nil {
		return nil, err
	}

	events := make(chan observabilitymodel.Event)
	ctx = withSessionID(ctx, snapshot.SessionID)
	run := graphRun{
		runID:     snapshot.RunID,
		agentID:   snapshot.AgentID,
		sessionID: snapshot.SessionID,
		input:     snapshot.Input,
	}
	go s.resumeGraph(ctx, run, definition, *snapshot, humanInput, events)
	return events, nil
}

// RunNode executes one node without walking the whole workflow graph.
func (s *Service) RunNode(
	ctx context.Context,
	agentID string,
	nodeID string,
	request workflowdto.RunRequest,
) (<-chan observabilitymodel.Event, error) {
	definition, err := s.dslReader.GetDefinition(ctx, agentID)
	if err != nil {
		return nil, err
	}
	node, err := s.findNode(definition, nodeID)
	if err != nil {
		return nil, err
	}
	runID, err := s.newRunID()
	if err != nil {
		return nil, err
	}

	events := make(chan observabilitymodel.Event)
	ctx = withSessionID(ctx, request.SessionID)
	go s.executeNodes(ctx, runID, []agentdsldto.Node{node}, request.Input, events)
	return events, nil
}

// graphRun carries run-scoped identifiers through graph execution.
type graphRun struct {
	runID     string
	agentID   string
	sessionID string
	input     string
}

func (s *Service) executeNodes(
	ctx context.Context,
	runID string,
	nodes []agentdsldto.Node,
	input any,
	events chan<- observabilitymodel.Event,
) {
	defer close(events)
	defer func() {
		if recovered := recover(); recovered != nil {
			if s.logger != nil {
				s.logger.Error(ctx, "workflow execution panic", "run_id", runID, "panic", recovered)
			}
		}
	}()

	run := graphRun{runID: runID, input: s.inputText(input)}
	current := input
	for _, node := range nodes {
		result := s.executeNode(ctx, run, node, current, events)
		if !result.ok {
			return
		}
		current = result.output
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
	defer func() {
		if recovered := recover(); recovered != nil {
			if s.logger != nil {
				s.logger.Error(ctx, "workflow execution panic", "run_id", run.runID, "panic", recovered)
			}
		}
	}()
	s.driveGraph(ctx, run, definition, input, events, graphState{})
}

// resumeGraph rebuilds graph state from a snapshot, resumes the suspended agent
// node with human input, then continues the remaining graph under the same run id.
func (s *Service) resumeGraph(
	ctx context.Context,
	run graphRun,
	definition *agentdsldto.AgentDefinition,
	snapshot agentrunmodel.RunSnapshot,
	humanInput string,
	events chan<- observabilitymodel.Event,
) {
	defer close(events)
	defer func() {
		if recovered := recover(); recovered != nil {
			if s.logger != nil {
				s.logger.Error(ctx, "workflow resume panic", "run_id", run.runID, "panic", recovered)
			}
		}
	}()

	node, err := s.findNode(definition, snapshot.SuspendedNode)
	if err != nil {
		s.emitGraphFailure(run.runID, run.input, err, events)
		return
	}

	startedAt := time.Now().UTC()
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID:     run.runID,
		NodeID:    node.ID,
		NodeType:  string(node.Type),
		Status:    observabilitymodel.EventStatusStarted,
		Timestamp: startedAt,
		Input:     map[string]any{"resumed": true, "human_input": humanInput},
	})

	response, err := s.agentRunner.ResumeAgent(ctx, agentrundto.ResumeAgentRequest{
		RunID:       run.runID,
		NodeID:      node.ID,
		SessionID:   run.sessionID,
		Input:       snapshot.Input,
		HumanInput:  humanInput,
		Config:      toAgentConfig(node.Config),
		Messages:    fromSnapshotMessages(snapshot.Messages),
		PendingTool: fromSnapshotToolCall(snapshot.PendingTool),
	})
	if err != nil {
		s.emitNodeFailure(ctx, run.runID, node, humanInput, err, time.Since(startedAt).Milliseconds(), events)
		return
	}
	if response.Suspended {
		// A second suspension: persist a fresh snapshot and stop again.
		s.suspendRun(
			ctx,
			run,
			node,
			response.Suspension,
			response.Invocations,
			snapshot.CompletedNodes,
			snapshot.Outputs,
			events,
			startedAt,
		)
		return
	}

	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID:      run.runID,
		NodeID:     node.ID,
		NodeType:   string(node.Type),
		Status:     observabilitymodel.EventStatusCompleted,
		Timestamp:  time.Now().UTC(),
		Input:      map[string]any{"resumed": true},
		Output:     response.Text,
		Process:    invocationProcess(response.Invocations),
		DurationMS: time.Since(startedAt).Milliseconds(),
	})
	if s.snapshotStore != nil {
		if err := s.snapshotStore.Delete(ctx, run.runID); err != nil && s.logger != nil {
			s.logger.Error(ctx, "delete snapshot failed", "run_id", run.runID, "error", err)
		}
	}

	// Seed graph state: the suspended node plus everything completed before it.
	seed := graphState{
		completed: map[string]bool{node.ID: true},
		outputs:   map[string]any{node.ID: response.Text},
	}
	for _, id := range snapshot.CompletedNodes {
		seed.completed[id] = true
	}
	for id, value := range snapshot.Outputs {
		seed.outputs[id] = value
	}
	s.driveGraph(ctx, run, definition, run.input, events, seed)
}

// graphState seeds the driver with already-completed nodes (used by resume).
type graphState struct {
	completed map[string]bool
	outputs   map[string]any
}

// driveGraph is the shared readiness loop used by both fresh runs and resumes.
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
		s.emitGraphFailure(run.runID, input, err, events)
		return
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	pending := make(map[string]bool, len(definition.Nodes))
	completed := make(map[string]bool, len(definition.Nodes))
	failed := make(map[string]bool, len(definition.Nodes))
	outputs := make(map[string]any, len(definition.Nodes))
	errorsByNode := make(map[string]string)
	for _, node := range definition.Nodes {
		pending[node.ID] = true
	}
	for id := range seed.completed {
		completed[id] = true
		delete(pending, id)
	}
	for id, value := range seed.outputs {
		outputs[id] = value
	}

	for len(pending) > 0 {
		ready := graph.readyNodes(pending, completed, failed)
		if len(ready) == 0 {
			s.emitGraphFailure(run.runID, input, fmt.Errorf("workflow graph cannot make progress"), events)
			return
		}

		results := s.executeReadyNodes(runCtx, run, ready, graph, input, completed, outputs, errorsByNode, events)
		for _, result := range results {
			delete(pending, result.node.ID)
			if result.suspended {
				// Persist the HITL snapshot and stop the whole run.
				s.suspendRun(
					ctx,
					run,
					result.node,
					result.suspension,
					result.invocations,
					completedList(completed),
					outputStrings(outputs),
					events,
					result.startedAt,
				)
				cancel()
				return
			}
			if result.ok {
				completed[result.node.ID] = true
				outputs[result.node.ID] = result.output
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
}

func (s *Service) executeReadyNodes(
	ctx context.Context,
	run graphRun,
	nodes []agentdsldto.Node,
	graph executionGraph,
	initialInput any,
	completed map[string]bool,
	outputs map[string]any,
	errorsByNode map[string]string,
	events chan<- observabilitymodel.Event,
) []nodeExecutionResult {
	resultCh := make(chan nodeExecutionResult, len(nodes))
	limit := s.maxParallelNodes
	if limit > len(nodes) {
		limit = len(nodes)
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup

	for _, node := range nodes {
		node := node
		nodeInput := graph.nodeInput(node.ID, initialInput, outputs, errorsByNode)
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() {
				<-sem
			}()
			resultCh <- s.executeNode(ctx, run, node, nodeInput, events)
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
	events chan<- observabilitymodel.Event,
) nodeExecutionResult {
	startedAt := time.Now().UTC()
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID:     run.runID,
		NodeID:    node.ID,
		NodeType:  string(node.Type),
		Status:    observabilitymodel.EventStatusStarted,
		Timestamp: startedAt,
		Input:     input,
	})

	output, invocations, suspension, err := s.runNode(ctx, run, node, input)
	durationMS := time.Since(startedAt).Milliseconds()
	if err != nil {
		s.emitNodeFailure(ctx, run.runID, node, input, err, durationMS, events)
		return nodeExecutionResult{node: node, ok: false, err: err.Error()}
	}
	if suspension != nil {
		// Do not emit completed; the run is pausing. The waiting_human event is
		// emitted by suspendRun so it carries the human prompt.
		return nodeExecutionResult{
			node:        node,
			suspended:   true,
			suspension:  suspension,
			invocations: invocations,
			startedAt:   startedAt,
		}
	}

	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID:      run.runID,
		NodeID:     node.ID,
		NodeType:   string(node.Type),
		Status:     observabilitymodel.EventStatusCompleted,
		Timestamp:  time.Now().UTC(),
		Input:      input,
		Output:     output,
		Process:    invocationProcess(invocations),
		DurationMS: durationMS,
	})
	return nodeExecutionResult{node: node, output: output, ok: true}
}

func (s *Service) runNode(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	input any,
) (any, []agentrundto.Invocation, *agentrundto.Suspension, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	switch node.Type {
	case agentdsldto.NodeTypeTrigger:
		return input, nil, nil, nil
	case agentdsldto.NodeTypeAgent:
		response, err := s.agentRunner.RunAgent(ctx, agentrundto.RunAgentRequest{
			RunID:     run.runID,
			NodeID:    node.ID,
			SessionID: requestSessionIDFromContext(ctx),
			Input:     s.inputText(input),
			Config:    toAgentConfig(node.Config),
		})
		if err != nil {
			return nil, nil, nil, err
		}
		if response.Suspended {
			return nil, response.Invocations, response.Suspension, nil
		}
		return response.Text, response.Invocations, nil, nil
	case agentdsldto.NodeTypeEnd:
		return input, nil, nil, nil
	default:
		return nil, nil, nil, fmt.Errorf("unsupported node type %q", node.Type)
	}
}

// suspendRun persists the HITL snapshot and emits the waiting_human event.
func (s *Service) suspendRun(
	ctx context.Context,
	run graphRun,
	node agentdsldto.Node,
	suspension *agentrundto.Suspension,
	invocations []agentrundto.Invocation,
	completedNodes []string,
	outputs map[string]string,
	events chan<- observabilitymodel.Event,
	startedAt time.Time,
) {
	if suspension == nil {
		return
	}
	snapshot := agentrunmodel.RunSnapshot{
		RunID:          run.runID,
		AgentID:        run.agentID,
		SessionID:      run.sessionID,
		State:          agentrunmodel.RunStateWaitingHuman,
		SuspendedNode:  node.ID,
		Input:          run.input,
		HumanPrompt:    suspension.HumanPrompt,
		Messages:       toSnapshotMessages(suspension.Messages),
		PendingTool:    toSnapshotToolCall(suspension.PendingTool),
		CompletedNodes: completedNodes,
		Outputs:        outputs,
		CreatedAt:      time.Now().UTC(),
	}
	if s.snapshotStore != nil {
		if err := s.snapshotStore.Save(ctx, snapshot); err != nil && s.logger != nil {
			s.logger.Error(ctx, "save snapshot failed", "run_id", run.runID, "error", err)
		}
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID:      run.runID,
		NodeID:     node.ID,
		NodeType:   string(node.Type),
		Status:     observabilitymodel.EventStatusWaitingHuman,
		Timestamp:  time.Now().UTC(),
		Output:     map[string]any{"human_prompt": suspension.HumanPrompt},
		Process:    invocationProcess(invocations),
		DurationMS: time.Since(startedAt).Milliseconds(),
	})
}

func (s *Service) emitNodeFailure(
	ctx context.Context,
	runID string,
	node agentdsldto.Node,
	input any,
	err error,
	durationMS int64,
	events chan<- observabilitymodel.Event,
) {
	if s.logger != nil {
		s.logger.Error(ctx, "node execution failed", "run_id", runID, "node_id", node.ID, "error", err)
	}
	s.emitEvent(ctx, events, observabilitymodel.Event{
		RunID:      runID,
		NodeID:     node.ID,
		NodeType:   string(node.Type),
		Status:     observabilitymodel.EventStatusFailed,
		Timestamp:  time.Now().UTC(),
		Input:      input,
		Error:      err.Error(),
		DurationMS: durationMS,
	})
}

func toAgentConfig(config agentdsldto.AgentConfig) agentrundto.AgentConfig {
	return agentrundto.AgentConfig{
		Provider:         config.Provider,
		ModelID:          config.ModelID,
		SystemPrompt:     config.SystemPrompt,
		Temperature:      config.Temperature,
		SkillIDs:         append([]string(nil), config.SkillIDs...),
		MCPServerIDs:     append([]string(nil), config.MCPServerIDs...),
		MCPToolWhitelist: append([]string(nil), config.MCPToolWhitelist...),
		HITL:             config.HITL,
	}
}

func invocationProcess(invocations []agentrundto.Invocation) any {
	if len(invocations) == 0 {
		return nil
	}
	return invocations
}

func (s *Service) emitGraphFailure(
	runID string,
	input any,
	err error,
	events chan<- observabilitymodel.Event,
) {
	if s.logger != nil {
		s.logger.Error(context.Background(), "workflow graph failed", "run_id", runID, "error", err)
	}
	s.emitEvent(context.Background(), events, observabilitymodel.Event{
		RunID:     runID,
		NodeID:    "workflow",
		NodeType:  "workflow",
		Status:    observabilitymodel.EventStatusFailed,
		Timestamp: time.Now().UTC(),
		Input:     input,
		Error:     err.Error(),
	})
}

func (s *Service) emitEvent(
	ctx context.Context,
	events chan<- observabilitymodel.Event,
	event observabilitymodel.Event,
) {
	if s.eventSink != nil {
		if err := s.eventSink.RecordEvent(ctx, event); err != nil && s.logger != nil {
			s.logger.Error(ctx, "record trace event failed", "run_id", event.RunID, "node_id", event.NodeID, "error", err)
		}
	}
	events <- event
}

type nodeExecutionResult struct {
	node        agentdsldto.Node
	output      any
	invocations []agentrundto.Invocation
	ok          bool
	err         string
	suspended   bool
	suspension  *agentrundto.Suspension
	startedAt   time.Time
}

func completedList(completed map[string]bool) []string {
	ids := make([]string, 0, len(completed))
	for id := range completed {
		ids = append(ids, id)
	}
	return ids
}

func outputStrings(outputs map[string]any) map[string]string {
	result := make(map[string]string, len(outputs))
	for id, value := range outputs {
		if text, ok := value.(string); ok {
			result[id] = text
		}
	}
	return result
}

func toSnapshotMessages(messages []agentrundto.Message) []agentrunmodel.SnapshotMessage {
	result := make([]agentrunmodel.SnapshotMessage, 0, len(messages))
	for _, message := range messages {
		result = append(result, agentrunmodel.SnapshotMessage{
			Role:       message.Role,
			Content:    message.Content,
			ToolCallID: message.ToolCallID,
			ToolName:   message.ToolName,
		})
	}
	return result
}

func fromSnapshotMessages(messages []agentrunmodel.SnapshotMessage) []agentrundto.Message {
	result := make([]agentrundto.Message, 0, len(messages))
	for _, message := range messages {
		result = append(result, agentrundto.Message{
			Role:       message.Role,
			Content:    message.Content,
			ToolCallID: message.ToolCallID,
			ToolName:   message.ToolName,
		})
	}
	return result
}

func toSnapshotToolCall(toolCall agentrundto.ToolCall) agentrunmodel.SnapshotToolCall {
	return agentrunmodel.SnapshotToolCall{
		ID:        toolCall.ID,
		Name:      toolCall.Name,
		Arguments: toolCall.Arguments,
	}
}

func fromSnapshotToolCall(toolCall agentrunmodel.SnapshotToolCall) agentrundto.ToolCall {
	return agentrundto.ToolCall{
		ID:        toolCall.ID,
		Name:      toolCall.Name,
		Arguments: toolCall.Arguments,
	}
}

type executionGraph struct {
	nodes        []agentdsldto.Node
	nodeByID     map[string]agentdsldto.Node
	predecessors map[string][]string
	successors   map[string][]string
}

func newExecutionGraph(definition *agentdsldto.AgentDefinition) (executionGraph, error) {
	graph := executionGraph{
		nodes:        definition.Nodes,
		nodeByID:     make(map[string]agentdsldto.Node, len(definition.Nodes)),
		predecessors: make(map[string][]string, len(definition.Nodes)),
		successors:   make(map[string][]string, len(definition.Nodes)),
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
		graph.successors[edge.From] = append(graph.successors[edge.From], edge.To)
		graph.predecessors[edge.To] = append(graph.predecessors[edge.To], edge.From)
	}
	if err := graph.validateAcyclic(); err != nil {
		return executionGraph{}, err
	}
	return graph, nil
}

func (g executionGraph) readyNodes(
	pending map[string]bool,
	completed map[string]bool,
	failed map[string]bool,
) []agentdsldto.Node {
	ready := []agentdsldto.Node{}
	for _, node := range g.nodes {
		if !pending[node.ID] {
			continue
		}
		allPredecessorsDone := true
		for _, predecessorID := range g.predecessors[node.ID] {
			if !completed[predecessorID] && !failed[predecessorID] {
				allPredecessorsDone = false
				break
			}
		}
		if allPredecessorsDone {
			ready = append(ready, node)
		}
	}
	return ready
}

func (g executionGraph) nodeInput(
	nodeID string,
	initialInput any,
	outputs map[string]any,
	errorsByNode map[string]string,
) any {
	predecessors := g.predecessors[nodeID]
	if len(predecessors) == 0 {
		return initialInput
	}
	if len(predecessors) == 1 {
		predecessorID := predecessors[0]
		if errText, failed := errorsByNode[predecessorID]; failed {
			return map[string]any{
				"outputs": map[string]any{},
				"errors": map[string]string{
					predecessorID: errText,
				},
			}
		}
		return outputs[predecessorID]
	}

	branchOutputs := make(map[string]any, len(predecessors))
	branchErrors := make(map[string]string)
	for _, predecessorID := range predecessors {
		if value, ok := outputs[predecessorID]; ok {
			branchOutputs[predecessorID] = value
		}
		if value, ok := errorsByNode[predecessorID]; ok {
			branchErrors[predecessorID] = value
		}
	}
	return map[string]any{
		"outputs": branchOutputs,
		"errors":  branchErrors,
	}
}

func (g executionGraph) validateAcyclic() error {
	indegree := make(map[string]int, len(g.nodes))
	for _, node := range g.nodes {
		indegree[node.ID] = len(g.predecessors[node.ID])
	}
	queue := make([]string, 0, len(g.nodes))
	for _, node := range g.nodes {
		if indegree[node.ID] == 0 {
			queue = append(queue, node.ID)
		}
	}

	visited := 0
	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		visited++
		for _, nextID := range g.successors[currentID] {
			indegree[nextID]--
			if indegree[nextID] == 0 {
				queue = append(queue, nextID)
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
	value, ok := ctx.Value(sessionIDContextKey{}).(string)
	if !ok {
		return ""
	}
	return value
}

func (s *Service) linearNodes(definition *agentdsldto.AgentDefinition) ([]agentdsldto.Node, error) {
	nodeByID := make(map[string]agentdsldto.Node, len(definition.Nodes))
	outgoing := make(map[string]string, len(definition.Edges))
	incomingCount := make(map[string]int, len(definition.Nodes))
	var triggerID string

	for _, node := range definition.Nodes {
		nodeByID[node.ID] = node
		if node.Type == agentdsldto.NodeTypeTrigger {
			triggerID = node.ID
		}
	}
	for _, edge := range definition.Edges {
		if _, exists := outgoing[edge.From]; exists {
			return nil, fmt.Errorf("m1 only supports one outgoing edge per node")
		}
		outgoing[edge.From] = edge.To
		incomingCount[edge.To]++
		if incomingCount[edge.To] > 1 {
			return nil, fmt.Errorf("m1 only supports one incoming edge per node")
		}
	}

	ordered := make([]agentdsldto.Node, 0, len(definition.Nodes))
	visited := map[string]bool{}
	currentID := triggerID
	for currentID != "" {
		if visited[currentID] {
			return nil, fmt.Errorf("workflow contains a cycle")
		}
		node, exists := nodeByID[currentID]
		if !exists {
			return nil, fmt.Errorf("node %q not found", currentID)
		}
		ordered = append(ordered, node)
		visited[currentID] = true
		currentID = outgoing[currentID]
	}
	if len(ordered) != len(definition.Nodes) {
		return nil, fmt.Errorf("workflow is not a single linear chain")
	}
	if len(ordered) != 3 {
		return nil, fmt.Errorf("m1 chain must contain exactly three nodes")
	}
	if ordered[0].Type != agentdsldto.NodeTypeTrigger ||
		ordered[1].Type != agentdsldto.NodeTypeAgent ||
		ordered[2].Type != agentdsldto.NodeTypeEnd {
		return nil, fmt.Errorf("m1 chain must be trigger to agent to end")
	}
	return ordered, nil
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
	switch value := input.(type) {
	case nil:
		return ""
	case string:
		return value
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return fmt.Sprint(value)
		}
		return string(data)
	}
}

func (s *Service) newRunID() (string, error) {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("create run id: %w", err)
	}
	return "run_" + hex.EncodeToString(buffer), nil
}
