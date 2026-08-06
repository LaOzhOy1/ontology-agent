// Package dto defines Agent DSL service transfer objects.
package dto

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

// AgentDefinition is the validated Agent DSL returned by the DSL service.
type AgentDefinition struct {
	ID        string          `json:"id"`
	Execution ExecutionConfig `json:"execution,omitempty"`
	Viewport  *Viewport       `json:"viewport,omitempty"`
	Nodes     []Node          `json:"nodes"`
	Edges     []Edge          `json:"edges"`
}

type Viewport struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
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

type TriggerConfig struct {
	InputVariable string `json:"input_variable,omitempty"`
	InputType     string `json:"input_type,omitempty"`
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

type OutputMapping struct {
	Name   string `json:"name"`
	Parser string `json:"parser"`
}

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

type ValueSchema struct {
	Type       string                 `json:"type"`
	Items      *ValueSchema           `json:"items,omitempty"`
	Properties map[string]ValueSchema `json:"properties,omitempty"`
}

type CodeConfig struct {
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
