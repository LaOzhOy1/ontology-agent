// Package model defines Agent run state-machine structures.
package model

import "time"

// RunState is the AgentRun lifecycle state.
type RunState string

// DefinitionSource identifies which Agent definition a run executes.
type DefinitionSource string

const (
	// RunStateRunning means the run is actively executing.
	RunStateRunning RunState = "running"
	// RunStateWaitingHuman means the run is suspended awaiting human input (HITL).
	RunStateWaitingHuman RunState = "waiting_human"
	// RunStateCompleted means the run finished successfully.
	RunStateCompleted RunState = "completed"
	// RunStateFailed means the run finished with an error.
	RunStateFailed RunState = "failed"

	// DefinitionSourcePublished executes the active published definition.
	DefinitionSourcePublished DefinitionSource = "published"
	// DefinitionSourceDraft executes the current editable draft for debugging.
	DefinitionSourceDraft DefinitionSource = "draft"
)

// SnapshotMessage is one persisted conversational turn in a suspended run.
type SnapshotMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
	ToolName         string         `json:"tool_name,omitempty"`
	ToolArguments    map[string]any `json:"tool_arguments,omitempty"`
}

// SnapshotToolCall is the pending tool call captured at suspension time.
type SnapshotToolCall struct {
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// SnapshotTodoItem is one persisted todo_write checklist entry.
type SnapshotTodoItem struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

// RunSnapshot is the durable HITL suspension record.
//
// It captures both the agent-level tool-loop state (messages + pending tool)
// and the workflow-level graph state (completed nodes + their outputs) so a
// resume can rebuild the exact execution position after a process restart.
type RunSnapshot struct {
	RunID              string             `json:"run_id"`
	AgentID            string             `json:"agent_id"`
	DefinitionRecordID uint64             `json:"definition_record_id,omitempty"`
	DefinitionSource   DefinitionSource   `json:"definition_source,omitempty"`
	SessionID          string             `json:"session_id,omitempty"`
	State              RunState           `json:"state"`
	SuspendedNode      string             `json:"suspended_node"`
	Input              any                `json:"input"`
	HumanPrompt        string             `json:"human_prompt"`
	HumanOptions       []HumanOption      `json:"human_options,omitempty"`
	Messages           []SnapshotMessage  `json:"messages"`
	PendingTool        SnapshotToolCall   `json:"pending_tool"`
	Todos              []SnapshotTodoItem `json:"todos,omitempty"`
	CompletedNodes     []string           `json:"completed_nodes,omitempty"`
	SkippedNodes       []string           `json:"skipped_nodes,omitempty"`
	Outputs            map[string]any     `json:"outputs,omitempty"`
	RouteHandles       map[string]string  `json:"route_handles,omitempty"`
	CreatedAt          time.Time          `json:"created_at"`
}

type HumanOption struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Value          any    `json:"value,omitempty"`
	AllowTextInput bool   `json:"allow_text_input,omitempty"`
}
