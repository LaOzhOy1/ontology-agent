// Package model defines persisted Agent DSL structures.
package model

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

// AgentDefinition is the root DSL document.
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

// SemanticBundleReference locks one workflow to a published, immutable
// ontology + mapping + ruleset combination. OntologyRef remains available as
// a migration fallback while bundle publication is introduced.
//
// Deprecated: the standalone ontology service path uses OntologyBinding
// instead; this type is removed once the legacy skill path is deleted.
type SemanticBundleReference struct {
	BundleID string `json:"bundle_id"`
	Version  string `json:"version"`
}

// OntologyReference binds an Agent to one published registry version. Embedded
// files may coexist temporarily as a migration fallback.
//
// Deprecated: the standalone ontology service path uses OntologyBinding
// instead; this type is removed once the legacy skill path is deleted.
type OntologyReference struct {
	Namespace  string `json:"namespace"`
	OntologyID string `json:"ontology_id"`
	Version    string `json:"version"`
}

// OntologyBinding binds an Agent to one ontology and its data mappings served
// by the standalone ontology service. At run time the values are injected as
// default arguments into MCP tool calls whose schema declares them, so the
// model only supplies business parameters such as question or sparql.
type OntologyBinding struct {
	OntologyID string   `json:"ontology_id"`
	Version    string   `json:"version,omitempty"`
	MappingIDs []string `json:"mapping_ids,omitempty"`
}

// FundaryPipelineBinding selects the Fundary pipeline whose compiled
// CapabilityCatalog is injected into the Agent's local Skill runtime.
type FundaryPipelineBinding struct {
	PipelineID string `json:"pipeline_id"`
	SchemaID   string `json:"schema_id,omitempty"`
}

// TTLFile stores one uploaded Turtle source with integrity metadata. Agent
// creation supplies an ontology TBox and an R2RML mapping as a required pair.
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

// Viewport stores the editor camera independently from workflow execution.
type Viewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

// Group is a purely visual editor annotation: a named rectangle on the canvas
// (e.g. "准备阶段") that visually contains several nodes. It carries no
// execution semantics; membership is derived geometrically from node positions.
type Group struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Position stores a node's coordinates in workflow space.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ExecutionConfig defines graph-level runtime policy.
type ExecutionConfig struct {
	FailureStrategy FailureStrategy `json:"failure_strategy,omitempty"`
}

// Node keeps node-specific configuration separate. LegacyConfig only exists
// so definitions written before typed configs can still be loaded.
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

// ToolConfig invokes one Skill tool deterministically without an LLM tool
// selection round. The output always exposes content and data.
type ToolConfig struct {
	SkillID   string            `json:"skill_id"`
	ToolName  string            `json:"tool_name"`
	Inputs    []VariableBinding `json:"inputs,omitempty"`
	TimeoutMS int               `json:"timeout_ms,omitempty"`
}

// TriggerConfig describes the workflow input exposed to downstream nodes.
type TriggerConfig struct {
	InputVariable string            `json:"input_variable,omitempty"`
	InputType     string            `json:"input_type,omitempty"`
	Variables     []TriggerVariable `json:"variables,omitempty"`
}

// TriggerVariable declares one named user input field addressable as
// sys.input.<name>.
type TriggerVariable struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Required bool   `json:"required,omitempty"`
	Default  any    `json:"default,omitempty"`
}

// Edge defines a directed graph edge. SourceHandle selects an If/Else branch.
type Edge struct {
	From         string `json:"from"`
	To           string `json:"to"`
	SourceHandle string `json:"source_handle,omitempty"`
}

// Selector is a stable structured variable path, for example
// ["code_1", "profile", "name"].
type Selector []string

// VariableBinding maps a node input name to a workflow variable.
type VariableBinding struct {
	Name     string   `json:"name"`
	Selector Selector `json:"selector"`
	Source   string   `json:"source,omitempty"` // variable or constant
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

// AgentConfig contains the model adapter settings for an agent node.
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

// RetryConfig controls bounded retries for agent/tool execution nodes.
type RetryConfig struct {
	Enabled         bool `json:"enabled,omitempty"`
	MaxRetries      int  `json:"max_retries,omitempty"`
	RetryIntervalMS int  `json:"retry_interval_ms,omitempty"`
}

// ValueSchema describes a JSON-compatible output value.
type ValueSchema struct {
	Type       string                 `json:"type"`
	Items      *ValueSchema           `json:"items,omitempty"`
	Properties map[string]ValueSchema `json:"properties,omitempty"`
}

// CodeConfig defines executable JavaScript and its workflow bindings.
type CodeConfig struct {
	Operation      string                 `json:"operation,omitempty"`
	Language       string                 `json:"language"`
	Code           string                 `json:"code"`
	Inputs         []VariableBinding      `json:"inputs,omitempty"`
	Outputs        map[string]ValueSchema `json:"outputs,omitempty"`
	ResultVariable string                 `json:"result_variable,omitempty"`
	TimeoutMS      int                    `json:"timeout_ms,omitempty"`
}

// Condition compares a selected workflow value with either a literal or
// another selected value.
type Condition struct {
	Selector      Selector `json:"selector"`
	Operator      string   `json:"operator"`
	Value         any      `json:"value,omitempty"`
	ValueSelector Selector `json:"value_selector,omitempty"`
}

// ConditionCase is evaluated in order by an If/Else node.
type ConditionCase struct {
	ID              string      `json:"id"`
	LogicalOperator string      `json:"logical_operator,omitempty"`
	Conditions      []Condition `json:"conditions"`
}

// IfElseConfig defines ordered cases and the fallback branch handle.
type IfElseConfig struct {
	Cases      []ConditionCase `json:"cases"`
	ElseCaseID string          `json:"else_case_id,omitempty"`
	Loop       LoopConfig      `json:"loop,omitempty"`
}

// LoopConfig turns one If/Else branch into a bounded back edge. All other
// branches leave the loop and continue through the graph.
type LoopConfig struct {
	Enabled        bool   `json:"enabled,omitempty"`
	ContinueCaseID string `json:"continue_case_id,omitempty"`
	MaxIterations  int    `json:"max_iterations,omitempty"`
}

// Subgraph is the body executed once for every item of a For node.
type Subgraph struct {
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

// ForConfig defines a PortAI-style iteration container.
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
// The first selector that resolves becomes the node's "output"; unreached
// branches fail to resolve and are skipped, mirroring PortAI's variable pool.
type AggregatorConfig struct {
	Variables  []Selector `json:"variables"`
	OutputType string     `json:"output_type,omitempty"`
}

// EndConfig lets the terminal node pick upstream variables and rename them into
// the workflow's final output. An empty Outputs list preserves the legacy
// pass-through behavior for drafts authored before typed end outputs.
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

// ParameterExtractConfig drives an LLM to extract structured parameters.
type ParameterExtractConfig struct {
	Provider      string               `json:"provider"`
	ModelID       string               `json:"model_id"`
	Temperature   float64              `json:"temperature"`
	Instruction   string               `json:"instruction"`
	QuerySelector Selector             `json:"query_selector,omitempty"`
	Parameters    []ExtractorParameter `json:"parameters"`
}

// ExtractorParameter declares one field the extractor should pull from the query.
type ExtractorParameter struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}
