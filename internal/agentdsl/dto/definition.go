// Package dto defines Agent DSL service transfer objects.
package dto

// NodeType identifies a workflow node kind.
type NodeType string

const (
	NodeTypeTrigger    NodeType = "trigger"
	NodeTypeAgent      NodeType = "agent"
	NodeTypeTool       NodeType = "tool"
	NodeTypeCode       NodeType = "code"
	NodeTypeIfElse     NodeType = "if_else"
	NodeTypeFor        NodeType = "for"
	NodeTypeAggregator NodeType = "variable_aggregator"
	NodeTypeAssigner   NodeType = "assigner"
	NodeTypeParamExtr  NodeType = "parameter_extractor"
	NodeTypeEnd        NodeType = "end"
)

// FailureStrategy controls how a workflow handles branch failures.
type FailureStrategy string

const (
	FailureStrategyFailFast   FailureStrategy = "fail_fast"
	FailureStrategyBestEffort FailureStrategy = "best_effort"
)

// AgentDefinition is the validated Agent DSL returned by the DSL service.
type AgentDefinition struct {
	ID                   string                   `json:"id"`
	Execution            ExecutionConfig          `json:"execution,omitempty"`
	Viewport             *Viewport                `json:"viewport,omitempty"`
	SemanticBundleRef    *SemanticBundleReference `json:"semantic_bundle_ref,omitempty"` // Deprecated: superseded by OntologyBinding; kept for the legacy skill-based ontology path until Phase 5.
	OntologyRef          *OntologyReference       `json:"ontology_ref,omitempty"`        // Deprecated: superseded by OntologyBinding; kept for the legacy skill-based ontology path until Phase 5.
	OntologyBinding      *OntologyBinding         `json:"ontology_binding,omitempty"`
	FundaryPipeline      *FundaryPipelineBinding  `json:"fundary_pipeline,omitempty"`
	OntologyFile         *TTLFile                 `json:"ontology_file,omitempty"`
	MappingFile          *TTLFile                 `json:"mapping_file,omitempty"`
	ChatVariables        []ChatVariableDecl       `json:"chat_variables,omitempty"`
	EnvironmentVariables []EnvVariableDecl        `json:"environment_variables,omitempty"`
	Groups               []Group                  `json:"groups,omitempty"`
	Nodes                []Node                   `json:"nodes"`
	Edges                []Edge                   `json:"edges"`
}

// SemanticBundleReference selects one immutable ontology, mapping, and ruleset release.
//
// Deprecated: the standalone ontology service path uses OntologyBinding
// instead; this type is removed once the legacy skill path is deleted.
type SemanticBundleReference struct {
	BundleID string `json:"bundle_id"`
	Version  string `json:"version"`
}

// OntologyReference selects one published ontology registry version.
//
// Deprecated: the standalone ontology service path uses OntologyBinding
// instead; this type is removed once the legacy skill path is deleted.
type OntologyReference struct {
	Namespace  string `json:"namespace"`
	OntologyID string `json:"ontology_id"`
	Version    string `json:"version"`
}

// OntologyBinding binds an Agent to one ontology and its data mappings served
// by the standalone ontology service. Runtime MCP tool calls receive these
// values as default arguments when the tool schema declares them.
type OntologyBinding struct {
	OntologyID string   `json:"ontology_id"`
	Version    string   `json:"version,omitempty"`
	MappingIDs []string `json:"mapping_ids,omitempty"`
}

// FundaryPipelineBinding selects one Fundary data pipeline at run time.
type FundaryPipelineBinding struct {
	PipelineID string `json:"pipeline_id"`
	SchemaID   string `json:"schema_id,omitempty"`
}

// TTLFile is an uploaded Turtle document embedded in the Agent definition.
type TTLFile struct {
	FileName  string `json:"file_name"`
	Content   string `json:"content"`
	MediaType string `json:"media_type,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
}

// ChatVariableDecl declares a conversation variable at the workflow top level.
type ChatVariableDecl struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	Default any    `json:"default,omitempty"`
}

// EnvVariableDecl declares a read-only environment variable whose value is
// stored inline in the DSL and injected into the "env" namespace at run time.
type EnvVariableDecl struct {
	Name  string `json:"name"`
	Value any    `json:"value,omitempty"`
}

type Viewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// Group is a purely visual editor annotation: a named rectangle on the canvas
// that visually contains several nodes. It carries no execution semantics;
// membership is derived geometrically from node positions.
type Group struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type ExecutionConfig struct {
	FailureStrategy FailureStrategy `json:"failure_strategy,omitempty"`
}

// Node contains exactly one config matching Type. LegacyConfig accepts the
// previous flat agent config on API input during migration.
type Node struct {
	ID               string                  `json:"id"`
	Type             NodeType                `json:"type"`
	Position         *Position               `json:"position,omitempty"`
	TriggerConfig    *TriggerConfig          `json:"trigger_config,omitempty"`
	AgentConfig      *AgentConfig            `json:"agent_config,omitempty"`
	ToolConfig       *ToolConfig             `json:"tool_config,omitempty"`
	CodeConfig       *CodeConfig             `json:"code_config,omitempty"`
	IfElseConfig     *IfElseConfig           `json:"if_else_config,omitempty"`
	ForConfig        *ForConfig              `json:"for_config,omitempty"`
	AggregatorConfig *AggregatorConfig       `json:"aggregator_config,omitempty"`
	AssignerConfig   *AssignerConfig         `json:"assigner_config,omitempty"`
	ParamExtrConfig  *ParameterExtractConfig `json:"parameter_extractor_config,omitempty"`
	EndConfig        *EndConfig              `json:"end_config,omitempty"`
	LegacyConfig     *AgentConfig            `json:"config,omitempty"`
}

// ToolConfig invokes one bound Skill tool directly from the workflow runtime.
type ToolConfig struct {
	SkillID   string            `json:"skill_id"`
	ToolName  string            `json:"tool_name"`
	Inputs    []VariableBinding `json:"inputs,omitempty"`
	TimeoutMS int               `json:"timeout_ms,omitempty"`
}

type TriggerConfig struct {
	InputVariable string            `json:"input_variable,omitempty"`
	InputType     string            `json:"input_type,omitempty"`
	Variables     []TriggerVariable `json:"variables,omitempty"`
}

// TriggerVariable declares one named user input field addressable as
// sys.input.<name>. Multiple fields let the entry node accept a structured
// input map instead of a single value.
type TriggerVariable struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Required bool   `json:"required,omitempty"`
	Default  any    `json:"default,omitempty"`
}

type Edge struct {
	From         string `json:"from"`
	To           string `json:"to"`
	SourceHandle string `json:"source_handle,omitempty"`
}

type Selector []string

type VariableBinding struct {
	Name     string   `json:"name"`
	Selector Selector `json:"selector"`
	Source   string   `json:"source,omitempty"`
	Value    any      `json:"value,omitempty"`
}

// StructuredOutput toggles a JSON-Schema-validated field on an agent node's
// output. Disabled by default: the node's output is always {text,
// finish_reason, think}; enabling this adds a "structured_output" field
// parsed from the model's response, mirroring PortAI's agent node.
type StructuredOutput struct {
	Enabled bool        `json:"enabled,omitempty"`
	Schema  ValueSchema `json:"schema,omitempty"`
}

type AgentConfig struct {
	Provider         string             `json:"provider"`
	ModelID          string             `json:"model_id"`
	SystemPrompt     string             `json:"system_prompt"`
	Temperature      float64            `json:"temperature"`
	Parameters       map[string]float64 `json:"parameters,omitempty"`
	InputMappings    []VariableBinding  `json:"input_mappings,omitempty"`
	StructuredOutput StructuredOutput   `json:"structured_output,omitempty"`
	SkillIDs         []string           `json:"skill_ids,omitempty"`
	MCPServerIDs     []string           `json:"mcp_server_ids,omitempty"`
	MCPToolWhitelist []string           `json:"mcp_tool_whitelist,omitempty"`
	HITL             bool               `json:"hitl,omitempty"`
	MemoryConfig     MemoryConfig       `json:"memory_config,omitempty"`
	RetryConfig      RetryConfig        `json:"retry_config,omitempty"`
	MaxToolRounds    int                `json:"max_tool_rounds,omitempty"`
	// EnableTodoList exposes the built-in todo_write tool to the agent node.
	EnableTodoList bool `json:"enable_todo_list,omitempty"`
}

// MemoryConfig controls optional short-term session memory for one Agent
// node. Memory is opt-in: history is only read and turns are only persisted
// when Enabled is true. Configured records that the author opened the memory
// settings and no longer affects runtime behavior.
type MemoryConfig struct {
	Configured bool `json:"configured,omitempty"`
	Enabled    bool `json:"enabled,omitempty"`
	WindowSize int  `json:"window_size,omitempty"`
}

type RetryConfig struct {
	Enabled         bool `json:"enabled,omitempty"`
	MaxRetries      int  `json:"max_retries,omitempty"`
	RetryIntervalMS int  `json:"retry_interval_ms,omitempty"`
}

type ValueSchema struct {
	Type       string                 `json:"type"`
	Items      *ValueSchema           `json:"items,omitempty"`
	Properties map[string]ValueSchema `json:"properties,omitempty"`
}

type CodeConfig struct {
	Operation      string                 `json:"operation,omitempty"`
	Language       string                 `json:"language"`
	Code           string                 `json:"code"`
	Inputs         []VariableBinding      `json:"inputs,omitempty"`
	Outputs        map[string]ValueSchema `json:"outputs,omitempty"`
	ResultVariable string                 `json:"result_variable,omitempty"`
	TimeoutMS      int                    `json:"timeout_ms,omitempty"`
}

type Condition struct {
	Selector      Selector `json:"selector"`
	Operator      string   `json:"operator"`
	Value         any      `json:"value,omitempty"`
	ValueSelector Selector `json:"value_selector,omitempty"`
}

type ConditionCase struct {
	ID              string      `json:"id"`
	LogicalOperator string      `json:"logical_operator,omitempty"`
	Conditions      []Condition `json:"conditions"`
}

type IfElseConfig struct {
	Cases      []ConditionCase `json:"cases"`
	ElseCaseID string          `json:"else_case_id,omitempty"`
	Loop       LoopConfig      `json:"loop,omitempty"`
}

type LoopConfig struct {
	Enabled        bool   `json:"enabled,omitempty"`
	ContinueCaseID string `json:"continue_case_id,omitempty"`
	MaxIterations  int    `json:"max_iterations,omitempty"`
}

type Subgraph struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

type ForConfig struct {
	IteratorSelector Selector `json:"iterator_selector"`
	OutputSelector   Selector `json:"output_selector"`
	ItemVariable     string   `json:"item_variable,omitempty"`
	IndexVariable    string   `json:"index_variable,omitempty"`
	Parallelism      int      `json:"parallelism,omitempty"`
	ErrorMode        string   `json:"error_mode,omitempty"`
	MaxIterations    int      `json:"max_iterations,omitempty"`
	Body             Subgraph `json:"body"`
}

// AggregatorConfig merges mutually exclusive branch outputs into one variable.
// The first selector that resolves becomes the node's "output".
type AggregatorConfig struct {
	Variables  []Selector `json:"variables"`
	OutputType string     `json:"output_type,omitempty"`
}

// EndConfig lets the terminal node pick upstream variables and rename them into
// the workflow's final output. Empty Outputs preserves legacy pass-through.
type EndConfig struct {
	Outputs []EndOutput `json:"outputs,omitempty"`
	// ChatDisplay carries chat rendering switches; the runtime only passes it
	// through to the frontend and never consumes it.
	ChatDisplay *ChatDisplayConfig `json:"chat_display,omitempty"`
}

// ChatDisplayConfig toggles chat rendering features for the chat window.
type ChatDisplayConfig struct {
	Think    bool `json:"think"`
	TodoList bool `json:"todolist"`
}

// EndOutput binds one final output name to a variable selector.
type EndOutput struct {
	Name     string   `json:"name"`
	Selector Selector `json:"selector"`
}

// AssignerConfig writes values into declared conversation variables.
type AssignerConfig struct {
	Assignments []Assignment `json:"assignments"`
}

// Assignment writes the value at Selector into the chat variable Variable.
type Assignment struct {
	Variable string   `json:"variable"`
	Selector Selector `json:"selector"`
}

// ParameterExtractConfig drives an LLM to extract structured parameters from a
// query. Each declared parameter becomes an output variable; the reserved
// __is_success (1/0) and __reason outputs report extraction status.
type ParameterExtractConfig struct {
	Provider      string               `json:"provider"`
	ModelID       string               `json:"model_id"`
	Temperature   float64              `json:"temperature"`
	Instruction   string               `json:"instruction"`
	QuerySelector Selector             `json:"query_selector,omitempty"`
	Parameters    []ExtractorParameter `json:"parameters"`
}

// ExtractorParameter declares one field the extractor should pull from the
// query. Description guides the LLM; Enum constrains string values.
type ExtractorParameter struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}
