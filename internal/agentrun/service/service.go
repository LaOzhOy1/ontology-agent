// Package service runs agent nodes through model adapters.
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ontofly/internal/agentrun/dto"
	sessiondto "ontofly/internal/session/dto"
	sessionmodel "ontofly/internal/session/model"
	skilldto "ontofly/internal/skill/dto"
)

// SessionMemory reads and writes conversation history.
type SessionMemory interface {
	ListMessages(ctx context.Context, sessionID string) ([]sessiondto.Message, error)
	AppendMessage(ctx context.Context, request sessiondto.AppendMessageRequest) (*sessiondto.Message, error)
}

// SkillDispatcher lists and executes Skills bound to an Agent.
type SkillDispatcher interface {
	ListAllowed(ctx context.Context, allowedSkillIDs []string) ([]skilldto.Skill, error)
	Dispatch(ctx context.Context, request skilldto.DispatchRequest) (*skilldto.DispatchResponse, error)
}

// SkillInstructionProvider supplies non-callable workflow guidance for Skill bundles.
// It is optional so custom test and extension dispatchers remain compatible.
type SkillInstructionProvider interface {
	InstructionsAllowed(ctx context.Context, allowedSkillIDs []string) (string, error)
}

// MCPTools lists and calls tools exposed by bound MCP servers.
type MCPTools interface {
	ListTools(ctx context.Context, serverID string) ([]MCPTool, error)
	CallTool(ctx context.Context, serverID string, name string, arguments map[string]any) (string, error)
}

// toolRoute records where a tool call is dispatched: a local Skill, an MCP
// server, or a built-in runtime tool such as todo_write.
type toolRoute struct {
	mcp      bool
	builtin  bool
	serverID string
	// argNames holds the parameter names declared by the MCP tool's input
	// schema, used to target ontology binding injection at tools that
	// actually accept those arguments.
	argNames map[string]bool
}

// Service dispatches agent node requests to provider adapters.
type Service struct {
	adapters        map[string]Adapter
	sessionMemory   SessionMemory
	skillDispatcher SkillDispatcher
	mcpTools        MCPTools
}

const maxToolRounds = 6

// New creates an Agent runtime service with the legacy Anthropic default.
// New composition roots should prefer NewWithProvider so the enabled provider
// catalog remains the source of truth.
func New(defaultAdapter Adapter, sessionMemory SessionMemory, skillDispatcher ...SkillDispatcher) *Service {
	return NewWithProvider("anthropic", defaultAdapter, sessionMemory, skillDispatcher...)
}

// NewWithProvider creates an Agent runtime service with an explicit primary
// provider instead of coupling startup to a particular vendor.
func NewWithProvider(provider string, adapter Adapter, sessionMemory SessionMemory, skillDispatcher ...SkillDispatcher) *Service {
	service := &Service{
		adapters:        map[string]Adapter{},
		sessionMemory:   sessionMemory,
		skillDispatcher: nil,
	}
	service.WithAdapter(provider, adapter)
	if len(skillDispatcher) > 0 {
		service.skillDispatcher = skillDispatcher[0]
	}
	return service
}

// WithAdapter registers a model adapter for a provider name.
func (s *Service) WithAdapter(provider string, adapter Adapter) *Service {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" || adapter == nil {
		return s
	}
	if s.adapters == nil {
		s.adapters = map[string]Adapter{}
	}
	s.adapters[provider] = adapter
	return s
}

// WithMCPTools attaches an MCP tool source so bound MCP servers enter the tool loop.
func (s *Service) WithMCPTools(mcpTools MCPTools) *Service {
	s.mcpTools = mcpTools
	return s
}

// RunAgent executes a single agent node, running the full tool loop until the
// model returns text, the loop suspends for human input, or the round cap trips.
func (s *Service) RunAgent(ctx context.Context, request dto.RunAgentRequest) (*dto.RunAgentResponse, error) {
	adapter, err := s.adapterFor(request.Config.Provider)
	if err != nil {
		return nil, err
	}

	request.Config, err = s.configWithSkillInstructions(ctx, request.Config)
	if err != nil {
		return nil, err
	}
	messages, err := s.buildMessages(ctx, request)
	if err != nil {
		return nil, err
	}
	tools, routes, err := s.boundTools(ctx, request.Config)
	if err != nil {
		return nil, err
	}
	response, err := s.runToolLoop(
		ctx, adapter, request.RunID, request.NodeID, request.Config, messages, tools, routes,
		toSkillRuntime(request.ToolRuntime),
		request.ToolRuntime.OntologyBinding,
		request.ResponseFormat,
		request.OnTextDelta, request.OnTextReset,
		request.OnThinkDelta,
		request.OnTodoUpdate, nil,
	)
	if err != nil {
		return nil, err
	}
	if response.Suspended {
		return response, nil
	}
	if err := s.persistTurn(ctx, request.SessionID, request.Input, response.Text, request.Config.MemoryEnabled); err != nil {
		return nil, err
	}
	return response, nil
}

// ResumeAgent continues a suspended agent tool loop after human input arrives.
func (s *Service) ResumeAgent(ctx context.Context, request dto.ResumeAgentRequest) (*dto.RunAgentResponse, error) {
	adapter, err := s.adapterFor(request.Config.Provider)
	if err != nil {
		return nil, err
	}
	request.Config, err = s.configWithSkillInstructions(ctx, request.Config)
	if err != nil {
		return nil, err
	}
	tools, routes, err := s.boundTools(ctx, request.Config)
	if err != nil {
		return nil, err
	}

	// The human input becomes the result of the tool call that suspended the loop.
	messages := append([]dto.Message(nil), request.Messages...)
	messages = append(messages, dto.Message{
		Role:       "tool",
		Content:    request.HumanInput,
		ToolCallID: request.PendingTool.ID,
		ToolName:   request.PendingTool.Name,
	})

	response, err := s.runToolLoop(
		ctx, adapter, request.RunID, request.NodeID, request.Config, messages, tools, routes,
		toSkillRuntime(request.ToolRuntime),
		request.ToolRuntime.OntologyBinding,
		request.ResponseFormat,
		request.OnTextDelta, request.OnTextReset,
		request.OnThinkDelta,
		request.OnTodoUpdate, request.Todos,
	)
	if err != nil {
		return nil, err
	}
	if response.Suspended {
		return response, nil
	}
	if err := s.persistTurn(ctx, request.SessionID, request.Input, response.Text, request.Config.MemoryEnabled); err != nil {
		return nil, err
	}
	return response, nil
}

// boundTools assembles the tool set exposed to the model from bound Skills and
// MCP servers, and a route map used to dispatch each tool call back to its source.
func (s *Service) boundTools(ctx context.Context, config dto.AgentConfig) ([]dto.ToolDefinition, map[string]toolRoute, error) {
	tools := []dto.ToolDefinition{}
	routes := map[string]toolRoute{}

	if len(config.SkillIDs) > 0 && s.skillDispatcher != nil {
		skills, err := s.skillDispatcher.ListAllowed(ctx, config.SkillIDs)
		if err != nil {
			return nil, nil, err
		}
		for _, skill := range skills {
			tools = append(tools, dto.ToolDefinition{
				Name:        skill.Name,
				Description: skill.Description,
				Parameters:  skill.Parameters,
			})
			routes[skill.Name] = toolRoute{mcp: false}
		}
	}

	if len(config.MCPServerIDs) > 0 && s.mcpTools != nil {
		whitelist := toSet(config.MCPToolWhitelist)
		for _, serverID := range config.MCPServerIDs {
			mcpToolList, err := s.mcpTools.ListTools(ctx, serverID)
			if err != nil {
				return nil, nil, fmt.Errorf("list mcp tools for %q: %w", serverID, err)
			}
			for _, tool := range mcpToolList {
				if len(whitelist) > 0 && !whitelist[tool.Name] {
					continue
				}
				tools = append(tools, dto.ToolDefinition{
					Name:        tool.Name,
					Description: tool.Description,
					Parameters:  tool.InputSchema,
				})
				routes[tool.Name] = toolRoute{mcp: true, serverID: serverID, argNames: schemaPropertyNames(tool.InputSchema)}
			}
		}
	}

	if config.EnableTodoList {
		tools = append(tools, todoWriteToolDefinition())
		routes[todoWriteToolName] = toolRoute{builtin: true}
	}
	if config.HITL {
		if _, exists := routes[humanHandoffToolName]; !exists {
			tools = append(tools, humanHandoffToolDefinition())
			routes[humanHandoffToolName] = toolRoute{builtin: true}
		}
	}

	if len(tools) == 0 {
		return nil, nil, nil
	}
	return tools, routes, nil
}

func (s *Service) runToolLoop(
	ctx context.Context,
	adapter Adapter,
	runID string,
	nodeID string,
	config dto.AgentConfig,
	messages []dto.Message,
	tools []dto.ToolDefinition,
	routes map[string]toolRoute,
	toolRuntime skilldto.RuntimeContext,
	ontologyBinding *dto.OntologyBinding,
	responseFormat *dto.ResponseFormat,
	onTextDelta dto.TextDeltaHandler,
	onTextReset dto.TextResetHandler,
	onThinkDelta dto.ThinkDeltaHandler,
	onTodoUpdate dto.TodoUpdateHandler,
	initialTodos []dto.TodoItem,
) (*dto.RunAgentResponse, error) {
	invocations := []dto.Invocation{}
	todos := append([]dto.TodoItem(nil), initialTodos...)
	calledTools := []string{}
	roundLimit := config.MaxToolRounds
	if roundLimit <= 0 {
		roundLimit = maxToolRounds
	}
	for round := 0; round < roundLimit; round++ {
		modelStartedAt := time.Now().UTC()
		response, err := adapter.Invoke(ctx, dto.InvokeRequest{
			RunID:          runID,
			NodeID:         nodeID,
			Config:         config,
			Messages:       messages,
			Tools:          tools,
			ResponseFormat: responseFormatForRound(responseFormat, tools),
			OnTextDelta:    onTextDelta,
			OnThinkDelta:   onThinkDelta,
		})
		if err != nil {
			return nil, err
		}
		modelOutput := any(response.Text)
		if len(response.ToolCalls) > 0 {
			modelOutput = map[string]any{"tool_calls": response.ToolCalls}
		}
		invocations = append(invocations, dto.Invocation{
			Kind:       "llm",
			Name:       config.ModelID,
			Round:      round + 1,
			Status:     "completed",
			StartedAt:  modelStartedAt,
			DurationMS: time.Since(modelStartedAt).Milliseconds(),
			Input: map[string]any{
				"messages":    append([]dto.Message(nil), messages...),
				"temperature": config.Temperature,
				"tool_count":  len(tools),
			},
			Output: modelOutput,
		})
		if len(response.ToolCalls) == 0 {
			response.Invocations = append([]dto.Invocation(nil), invocations...)
			if len(todos) > 0 {
				response.Todos = append([]dto.TodoItem(nil), todos...)
			}
			return response, nil
		}
		if onTextReset != nil {
			onTextReset()
		}

		for _, toolCall := range response.ToolCalls {
			route, known := routes[toolCall.Name]
			if !known {
				return nil, fmt.Errorf("model requested unbound tool %q", toolCall.Name)
			}
			calledTools = append(calledTools, toolCall.Name+summarizeToolArgs(toolCall.Arguments))
			toolStartedAt := time.Now().UTC()
			invocation := dto.Invocation{
				Kind:      "skill",
				Name:      toolCall.Name,
				Round:     round + 1,
				Status:    "completed",
				StartedAt: toolStartedAt,
				Input:     toolCall.Arguments,
			}
			if route.mcp {
				invocation.Kind = "mcp"
			}
			if route.builtin {
				invocation.Kind = "builtin"
			}

			// Record the assistant's tool-call turn before executing it.
			messages = append(messages, dto.Message{
				Role:             "assistant",
				Content:          "tool_call:" + toolCall.Name,
				ReasoningContent: response.Think,
				ToolCallID:       toolCall.ID,
				ToolName:         toolCall.Name,
				ToolArguments:    toolCall.Arguments,
			})

			if route.builtin {
				if toolCall.Name == humanHandoffToolName {
					prompt, parseErr := parseHumanHandoffPrompt(toolCall.Arguments)
					if parseErr != nil {
						errContent := fmt.Sprintf(`{"error":true,"message":"tool %s rejected: %s"}`, toolCall.Name, parseErr.Error())
						invocation.Status = "failed"
						invocation.Output = errContent
						invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
						invocations = append(invocations, invocation)
						messages = append(messages, dto.Message{
							Role:       "tool",
							Content:    errContent,
							ToolCallID: toolCall.ID,
							ToolName:   toolCall.Name,
						})
						continue
					}
					invocation.Status = "waiting_human"
					invocation.Output = map[string]any{"human_prompt": prompt}
					invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
					invocations = append(invocations, invocation)
					return &dto.RunAgentResponse{
						Suspended:   true,
						Invocations: append([]dto.Invocation(nil), invocations...),
						Suspension: &dto.Suspension{
							Messages:    append([]dto.Message(nil), messages...),
							PendingTool: toolCall,
							HumanPrompt: prompt,
							Todos:       append([]dto.TodoItem(nil), todos...),
						},
					}, nil
				}
				parsed, parseErr := parseTodoWriteArguments(toolCall.Arguments)
				if parseErr != nil {
					errContent := fmt.Sprintf(`{"error":true,"message":"tool %s rejected: %s"}`, toolCall.Name, parseErr.Error())
					invocation.Status = "failed"
					invocation.Output = errContent
					invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
					invocations = append(invocations, invocation)
					messages = append(messages, dto.Message{
						Role:       "tool",
						Content:    errContent,
						ToolCallID: toolCall.ID,
						ToolName:   toolCall.Name,
					})
					continue
				}
				todos = parsed
				if onTodoUpdate != nil {
					onTodoUpdate(append([]dto.TodoItem(nil), todos...))
				}
				content := fmt.Sprintf(`{"ok":true,"count":%d}`, len(todos))
				invocation.Output = content
				invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
				invocations = append(invocations, invocation)
				messages = append(messages, dto.Message{
					Role:       "tool",
					Content:    content,
					ToolCallID: toolCall.ID,
					ToolName:   toolCall.Name,
				})
				continue
			}

			if route.mcp {
				arguments := InjectOntologyBindingArgs(ontologyBinding, route.argNames, toolCall.Arguments)
				content, err := s.mcpTools.CallTool(ctx, route.serverID, toolCall.Name, arguments)
				if err != nil {
					errContent := fmt.Sprintf(`{"error":true,"message":"tool %s failed: %s"}`, toolCall.Name, err.Error())
					invocation.Status = "failed"
					invocation.Output = errContent
					invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
					invocations = append(invocations, invocation)
					messages = append(messages, dto.Message{
						Role:       "tool",
						Content:    errContent,
						ToolCallID: toolCall.ID,
						ToolName:   toolCall.Name,
					})
					continue
				}
				invocation.Output = content
				invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
				invocations = append(invocations, invocation)
				messages = append(messages, dto.Message{
					Role:       "tool",
					Content:    content,
					ToolCallID: toolCall.ID,
					ToolName:   toolCall.Name,
				})
				continue
			}

			if s.skillDispatcher == nil {
				return nil, fmt.Errorf("model requested a skill but skill dispatcher is not configured")
			}
			result, err := s.skillDispatcher.Dispatch(ctx, skilldto.DispatchRequest{
				AllowedSkillIDs: config.SkillIDs,
				Name:            toolCall.Name,
				Arguments:       toolCall.Arguments,
				Runtime:         toolRuntime,
			})
			if err != nil {
				// Tool failure is not fatal: report the error back to the model
				// so it can decide to retry, skip, or produce a best-effort answer.
				errContent := fmt.Sprintf(`{"error":true,"message":"tool %s failed: %s"}`, toolCall.Name, err.Error())
				invocation.Status = "failed"
				invocation.Output = errContent
				invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
				invocations = append(invocations, invocation)
				messages = append(messages, dto.Message{
					Role:       "tool",
					Content:    errContent,
					ToolCallID: toolCall.ID,
					ToolName:   toolCall.Name,
				})
				continue
			}
			if result.NeedsHuman {
				invocation.Status = "waiting_human"
				invocation.Output = map[string]any{"human_prompt": result.HumanPrompt}
				invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
				invocations = append(invocations, invocation)
				// Suspend: the messages so far (including the assistant tool-call
				// turn, but NOT a tool result) are the resume point.
				return &dto.RunAgentResponse{
					Suspended:   true,
					Invocations: append([]dto.Invocation(nil), invocations...),
					Suspension: &dto.Suspension{
						Messages:     append([]dto.Message(nil), messages...),
						PendingTool:  toolCall,
						HumanPrompt:  result.HumanPrompt,
						HumanOptions: toAgentHumanOptions(result.HumanOptions),
						Todos:        append([]dto.TodoItem(nil), todos...),
					},
				}, nil
			}
			invocation.Output = result.Content
			invocation.DurationMS = time.Since(toolStartedAt).Milliseconds()
			invocations = append(invocations, invocation)
			messages = append(messages, dto.Message{
				Role:       "tool",
				Content:    result.Content,
				ToolCallID: toolCall.ID,
				ToolName:   toolCall.Name,
			})
		}
	}
	return nil, fmt.Errorf("tool loop exceeded %d rounds (calls: %s)", roundLimit, strings.Join(calledTools, ", "))
}

// summarizeToolArgs renders a short "({...})" suffix with the tool call
// arguments for loop-exhaustion diagnostics, capped to keep errors readable.
func summarizeToolArgs(arguments map[string]any) string {
	if len(arguments) == 0 {
		return ""
	}
	raw, err := json.Marshal(arguments)
	if err != nil {
		return ""
	}
	const maxLen = 120
	if len(raw) > maxLen {
		raw = append(raw[:maxLen], []byte("...")...)
	}
	return "(" + string(raw) + ")"
}

func (s *Service) configWithSkillInstructions(ctx context.Context, config dto.AgentConfig) (dto.AgentConfig, error) {
	if provider, ok := s.skillDispatcher.(SkillInstructionProvider); ok && len(config.SkillIDs) > 0 {
		instructions, err := provider.InstructionsAllowed(ctx, config.SkillIDs)
		if err != nil {
			return dto.AgentConfig{}, err
		}
		if strings.TrimSpace(instructions) != "" {
			config.SystemPrompt = strings.TrimSpace(config.SystemPrompt) + "\n\n[Bound Skill Instructions]\n" + instructions
		}
	}
	if config.EnableTodoList {
		config.SystemPrompt = strings.TrimSpace(config.SystemPrompt) + "\n\n" + todoListInstruction
	}
	if config.HITL {
		config.SystemPrompt = strings.TrimSpace(config.SystemPrompt) + "\n\n" + humanHandoffInstruction
	}
	return config, nil
}

// schemaPropertyNames extracts the declared parameter names from an MCP
// tool's JSON Schema input definition.
func schemaPropertyNames(schema map[string]any) map[string]bool {
	properties, ok := schema["properties"].(map[string]any)
	if !ok || len(properties) == 0 {
		return nil
	}
	names := make(map[string]bool, len(properties))
	for name := range properties {
		names[name] = true
	}
	return names
}

// InjectOntologyBindingArgs fills the Agent's ontology binding into an MCP
// tool call as default arguments. Non-empty values already supplied by the
// caller always win — the model sometimes sends blank placeholders ("" or [])
// for schema-required parameters, which are treated as missing — and only
// parameters the target tool's schema declares are injected, so unrelated MCP
// tools never receive ontology arguments.
func InjectOntologyBindingArgs(binding *dto.OntologyBinding, declared map[string]bool, args map[string]any) map[string]any {
	result := make(map[string]any, len(args)+3)
	for name, value := range args {
		result[name] = value
	}
	if binding == nil || len(declared) == 0 {
		return result
	}
	blankString := func(name string) bool {
		value, exists := result[name]
		if !exists {
			return true
		}
		text, ok := value.(string)
		return ok && strings.TrimSpace(text) == ""
	}
	emptyList := func(name string) bool {
		value, exists := result[name]
		if !exists {
			return true
		}
		list, ok := value.([]any)
		return ok && len(list) == 0
	}
	if blankString("ontology_id") && declared["ontology_id"] && binding.OntologyID != "" {
		result["ontology_id"] = binding.OntologyID
	}
	if blankString("version") && declared["version"] && binding.Version != "" {
		result["version"] = binding.Version
	}
	if emptyList("mapping_ids") && declared["mapping_ids"] && len(binding.MappingIDs) > 0 {
		result["mapping_ids"] = append([]string(nil), binding.MappingIDs...)
	}
	return result
}

func toSkillRuntime(runtime dto.ToolRuntimeContext) skilldto.RuntimeContext {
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

func responseFormatForRound(responseFormat *dto.ResponseFormat, tools []dto.ToolDefinition) *dto.ResponseFormat {
	if responseFormat == nil {
		return nil
	}
	for _, tool := range tools {
		// The built-in todo_write tool is loop infrastructure, not a model
		// tool binding conflict: structured output stays enabled for agents
		// that combine it with the todo list.
		if tool.Name != todoWriteToolName && tool.Name != humanHandoffToolName {
			return nil
		}
	}
	return responseFormat
}

func (s *Service) adapterFor(provider string) (Adapter, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	adapter := s.adapters[provider]
	if adapter == nil {
		return nil, fmt.Errorf("model adapter for provider %q is not configured", provider)
	}
	return adapter, nil
}

// buildMessages loads session history only when the agent node explicitly
// opts into memory (MemoryEnabled). Memory used to default to on; it is now
// opt-in, and MemoryConfigured no longer affects the behavior.
func (s *Service) buildMessages(ctx context.Context, request dto.RunAgentRequest) ([]dto.Message, error) {
	if !request.Config.MemoryEnabled || request.SessionID == "" || s.sessionMemory == nil {
		return []dto.Message{
			{
				Role:    sessionmodel.RoleUser,
				Content: request.Input,
			},
		}, nil
	}
	history, err := s.sessionMemory.ListMessages(ctx, request.SessionID)
	if err != nil {
		return nil, err
	}
	window := request.Config.MemoryWindowSize
	if window <= 0 {
		window = 6
	}
	maxMessages := window * 2
	if len(history) > maxMessages {
		history = history[len(history)-maxMessages:]
	}
	messages := make([]dto.Message, 0, len(history)+1)
	for _, message := range history {
		messages = append(messages, dto.Message{
			Role:    message.Role,
			Content: message.Content,
		})
	}
	messages = append(messages, dto.Message{
		Role:    sessionmodel.RoleUser,
		Content: request.Input,
	})
	return messages, nil
}

// persistTurn appends the user input and assistant answer to session memory
// only when the agent node explicitly opts into memory (MemoryEnabled). This
// keeps large upstream payloads out of the session store by default.
func (s *Service) persistTurn(ctx context.Context, sessionID string, input string, text string, memoryEnabled bool) error {
	if !memoryEnabled || sessionID == "" || s.sessionMemory == nil {
		return nil
	}
	if _, err := s.sessionMemory.AppendMessage(ctx, sessiondto.AppendMessageRequest{
		SessionID: sessionID,
		Role:      sessionmodel.RoleUser,
		Content:   input,
	}); err != nil {
		return err
	}
	if _, err := s.sessionMemory.AppendMessage(ctx, sessiondto.AppendMessageRequest{
		SessionID: sessionID,
		Role:      sessionmodel.RoleAssistant,
		Content:   text,
	}); err != nil {
		return err
	}
	return nil
}

func toAgentHumanOptions(options []skilldto.HumanOption) []dto.HumanOption {
	if len(options) == 0 {
		return nil
	}
	result := make([]dto.HumanOption, len(options))
	for i, option := range options {
		result[i] = dto.HumanOption{ID: option.ID, Label: option.Label, Value: option.Value, AllowTextInput: option.AllowTextInput}
	}
	return result
}

func toSet(values []string) map[string]bool {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}
