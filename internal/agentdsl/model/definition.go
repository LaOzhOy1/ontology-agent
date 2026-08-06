// Package model defines persisted Agent DSL structures.
package model

// NodeType identifies a workflow node kind.
type NodeType string

const (
	NodeTypeTrigger NodeType = "trigger"
	NodeTypeAgent   NodeType = "agent"
	NodeTypeCode    NodeType = "code"
	NodeTypeIfElse  NodeType = "if_else"
	NodeTypeFor     NodeType = "for"
	NodeTypeEnd     NodeType = "end"
)

// FailureStrategy controls how a workflow handles branch failures.
type FailureStrategy string

const (
	FailureStrategyFailFast   FailureStrategy = "fail_fast"
	FailureStrategyBestEffort FailureStrategy = "best_effort"
)

// AgentDefinition is the root DSL document.
type AgentDefinition struct {
	ID        string          `json:"id"`
	Execution ExecutionConfig `json:"execution,omitempty"`
	Viewport  *Viewport       `json:"viewport,omitempty"`
	Nodes     []Node          `json:"nodes"`
	Edges     []Edge          `json:"edges"`
}

// Viewport stores the editor camera independently from workflow execution.
type Viewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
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
	ID            string         `json:"id"`
	Type          NodeType       `json:"type"`
	Position      *Position      `json:"position,omitempty"`
	TriggerConfig *TriggerConfig `json:"trigger_config,omitempty"`
	AgentConfig   *AgentConfig   `json:"agent_config,omitempty"`
	CodeConfig    *CodeConfig    `json:"code_config,omitempty"`
	IfElseConfig  *IfElseConfig  `json:"if_else_config,omitempty"`
	ForConfig     *ForConfig     `json:"for_config,omitempty"`
	LegacyConfig  *AgentConfig   `json:"config,omitempty"`
}

// TriggerConfig describes the workflow input exposed to downstream nodes.
type TriggerConfig struct {
	InputVariable string `json:"input_variable,omitempty"`
	InputType     string `json:"input_type,omitempty"`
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

type OutputMapping struct {
	Name   string `json:"name"`
	Parser string `json:"parser"` // text, json, json_object, json_array, number, boolean, null
}

// AgentConfig contains the model adapter settings for an agent node.
type AgentConfig struct {
	Provider         string             `json:"provider"`
	ModelID          string             `json:"model_id"`
	SystemPrompt     string             `json:"system_prompt"`
	Temperature      float64            `json:"temperature"`
	Parameters       map[string]float64 `json:"parameters,omitempty"`
	InputMappings    []VariableBinding  `json:"input_mappings,omitempty"`
	OutputMappings   []OutputMapping    `json:"output_mappings,omitempty"`
	SkillIDs         []string           `json:"skill_ids,omitempty"`
	MCPServerIDs     []string           `json:"mcp_server_ids,omitempty"`
	MCPToolWhitelist []string           `json:"mcp_tool_whitelist,omitempty"`
	HITL             bool               `json:"hitl,omitempty"`
}

// ValueSchema describes a JSON-compatible output value.
type ValueSchema struct {
	Type       string                 `json:"type"`
	Items      *ValueSchema           `json:"items,omitempty"`
	Properties map[string]ValueSchema `json:"properties,omitempty"`
}

// CodeConfig defines executable JavaScript and its workflow bindings.
type CodeConfig struct {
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
