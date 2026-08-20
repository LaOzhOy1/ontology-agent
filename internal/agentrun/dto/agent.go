// Package dto defines Agent runtime transfer objects.
package dto

import (
	"time"

	ontologymodel "ontofly/internal/ontology/model"
)

// AgentConfig contains model adapter settings for one agent node.
type AgentConfig struct {
	Provider         string
	ModelID          string
	SystemPrompt     string
	Temperature      float64
	Parameters       map[string]float64
	SkillIDs         []string
	MCPServerIDs     []string
	MCPToolWhitelist []string
	HITL             bool
	// MemoryEnabled gates both history loading and turn persistence: session
	// memory is opt-in and stays off unless the node explicitly enables it.
	MemoryEnabled bool
	// MemoryConfigured only records that the author opened the memory
	// settings; it no longer affects runtime behavior.
	MemoryConfigured bool
	MemoryWindowSize int
	RetryEnabled     bool
	MaxRetries       int
	RetryIntervalMS  int
	MaxToolRounds    int
	// EnableTodoList exposes the built-in todo_write tool so the model can
	// maintain a task checklist during the run.
	EnableTodoList bool
}

// TodoItem is one entry of the agent-maintained task checklist.
type TodoItem struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

// TodoUpdateHandler receives the full todo list snapshot every time the model
// rewrites it through the built-in todo_write tool. It is an in-process
// callback and is never serialized into a provider request.
type TodoUpdateHandler func(todos []TodoItem)

// Message contains one conversational turn passed to a model adapter.
type Message struct {
	Role             string `json:"role"`
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	ToolCallID       string `json:"tool_call_id,omitempty"`
	ToolName         string `json:"tool_name,omitempty"`
	// ToolArguments preserves the assistant function-call payload for exact
	// OpenAI-compatible round trips after the tool result is appended.
	ToolArguments map[string]any `json:"tool_arguments,omitempty"`
}

// Invocation records one model, Skill, or MCP call performed inside an Agent node.
type Invocation struct {
	Kind       string    `json:"kind"`
	Name       string    `json:"name"`
	Round      int       `json:"round"`
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Input      any       `json:"input,omitempty"`
	Output     any       `json:"output,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// ToolDefinition describes a callable tool exposed to the model adapter.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ResponseFormat requests provider-native structured output when the selected
// model supports it. Callers must still validate the returned text.
type ResponseFormat struct {
	Type       string                `json:"type"`
	JSONSchema *JSONSchemaFormatSpec `json:"json_schema,omitempty"`
}

// JSONSchemaFormatSpec mirrors OpenAI-compatible json_schema response formats.
type JSONSchemaFormatSpec struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

// ToolCall asks the runtime to execute one tool.
type ToolCall struct {
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// TextDeltaHandler receives provider text fragments as they arrive. It is an
// in-process callback and is never serialized into a provider request.
type TextDeltaHandler func(delta string)

// ThinkDeltaHandler receives provider reasoning fragments as they arrive. Like
// TextDeltaHandler it is an in-process callback and is never serialized into a
// provider request.
type ThinkDeltaHandler func(delta string)

// TextResetHandler discards fragments from a model round that selected tools
// before the next model round starts.
type TextResetHandler func()

// OntologyDocument is one trusted Turtle artifact supplied by the published
// Agent definition rather than by model-generated tool arguments.
type OntologyDocument struct {
	FileName string
	Content  string
	SHA256   string
}

// ToolRuntimeContext carries immutable resources into local tool handlers.
type ToolRuntimeContext struct {
	AgentID               string
	SessionID             string
	SemanticBundleID      string
	SemanticBundleVersion string
	Ontology              *OntologyDocument
	Mapping               *OntologyDocument
	Capabilities          *ontologymodel.CapabilityCatalog
	OntologyBinding       *OntologyBinding
}

// OntologyBinding carries the Agent's ontology service binding into the tool
// loop so MCP tool calls receive ontology_id/version/mapping_ids as default
// arguments when the tool schema declares those parameters.
type OntologyBinding struct {
	OntologyID string
	Version    string
	MappingIDs []string
}

// Suspension carries the runtime state captured when an agent node pauses for human input.
type Suspension struct {
	Messages     []Message
	PendingTool  ToolCall
	HumanPrompt  string
	HumanOptions []HumanOption
	// Todos preserves the todo_write checklist snapshot across the suspension.
	Todos []TodoItem
}

type HumanOption struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Value          any    `json:"value,omitempty"`
	AllowTextInput bool   `json:"allow_text_input,omitempty"`
}

// RunAgentRequest asks the runtime service to execute one agent node.
type RunAgentRequest struct {
	RunID          string
	NodeID         string
	SessionID      string
	Input          string
	Config         AgentConfig
	ToolRuntime    ToolRuntimeContext
	ResponseFormat *ResponseFormat
	OnTextDelta    TextDeltaHandler
	OnTextReset    TextResetHandler
	OnThinkDelta   ThinkDeltaHandler
	OnTodoUpdate   TodoUpdateHandler
}

// RunAgentResponse contains the adapter text output.
type RunAgentResponse struct {
	Text string
	// Think holds provider reasoning content when the model returns it.
	Think string
	// FinishReason is the provider's completion reason (e.g. "stop").
	FinishReason string
	ToolCalls    []ToolCall
	Invocations  []Invocation
	// Todos is the final todo_write checklist snapshot. It stays nil when the
	// todo list tool is disabled or the model never called it.
	Todos []TodoItem
	// Suspended is true when the agent paused mid tool loop for human input.
	Suspended  bool
	Suspension *Suspension
}

// ResumeAgentRequest continues a suspended agent tool loop with human input.
type ResumeAgentRequest struct {
	RunID       string
	NodeID      string
	SessionID   string
	Input       string
	HumanInput  string
	Config      AgentConfig
	ToolRuntime ToolRuntimeContext
	Messages    []Message
	PendingTool ToolCall
	// Todos restores the todo_write checklist snapshot captured at suspension.
	Todos          []TodoItem
	ResponseFormat *ResponseFormat
	OnTextDelta    TextDeltaHandler
	OnTextReset    TextResetHandler
	OnThinkDelta   ThinkDeltaHandler
	OnTodoUpdate   TodoUpdateHandler
}

// InvokeRequest is the fully assembled model adapter request.
type InvokeRequest struct {
	RunID          string
	NodeID         string
	Input          string
	Config         AgentConfig
	Messages       []Message
	Tools          []ToolDefinition
	ResponseFormat *ResponseFormat
	OnTextDelta    TextDeltaHandler
	OnThinkDelta   ThinkDeltaHandler
}
