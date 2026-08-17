// Package model defines Skill metadata.
package model

// Skill describes one reusable instruction bundle and the tools it exposes.
type Skill struct {
	Name         string
	Description  string
	Instructions string
	Tools        []Tool
}

// Tool describes one callable capability owned by a Skill.
type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any
	HandlerRef  string
}

// Result contains a Skill execution result.
type Result struct {
	Content string
	Data    any
	// NeedsHuman signals the runtime to suspend the tool loop for human input (HITL).
	NeedsHuman bool
	// HumanPrompt is the question shown to the human when NeedsHuman is true.
	HumanPrompt  string
	HumanOptions []HumanOption
}

type HumanOption struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Value          any    `json:"value,omitempty"`
	AllowTextInput bool   `json:"allow_text_input,omitempty"`
}
