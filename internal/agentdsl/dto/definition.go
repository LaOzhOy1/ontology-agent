// Package dto defines Agent DSL service transfer objects.
package dto

// NodeType identifies the supported M1 workflow node kinds.
type NodeType string

const (
	// NodeTypeTrigger starts a workflow run.
	NodeTypeTrigger NodeType = "trigger"
	// NodeTypeAgent executes one model call.
	NodeTypeAgent NodeType = "agent"
	// NodeTypeEnd completes a workflow run.
	NodeTypeEnd NodeType = "end"
)

// FailureStrategy controls how a workflow handles branch failures.
type FailureStrategy string

const (
	// FailureStrategyFailFast stops the workflow when any node fails.
	FailureStrategyFailFast FailureStrategy = "fail_fast"
	// FailureStrategyBestEffort lets downstream fan-in continue with partial results.
	FailureStrategyBestEffort FailureStrategy = "best_effort"
)

// AgentDefinition is the validated Agent DSL returned by the DSL service.
type AgentDefinition struct {
	ID        string          `json:"id"`
	Execution ExecutionConfig `json:"execution,omitempty"`
	Nodes     []Node          `json:"nodes"`
	Edges     []Edge          `json:"edges"`
}

// ExecutionConfig defines graph-level runtime policy.
type ExecutionConfig struct {
	FailureStrategy FailureStrategy `json:"failure_strategy,omitempty"`
}

// Node defines one validated workflow node.
type Node struct {
	ID     string      `json:"id"`
	Type   NodeType    `json:"type"`
	Config AgentConfig `json:"config,omitempty"`
}

// Edge defines a directed graph edge.
type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// AgentConfig contains the model adapter settings for an agent node.
type AgentConfig struct {
	Provider         string   `json:"provider"`
	ModelID          string   `json:"model_id"`
	SystemPrompt     string   `json:"system_prompt"`
	Temperature      float64  `json:"temperature"`
	SkillIDs         []string `json:"skill_ids,omitempty"`
	MCPServerIDs     []string `json:"mcp_server_ids,omitempty"`
	MCPToolWhitelist []string `json:"mcp_tool_whitelist,omitempty"`
	HITL             bool     `json:"hitl,omitempty"`
}
