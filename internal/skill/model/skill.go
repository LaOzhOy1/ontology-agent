// Package model defines Skill metadata.
package model

// Skill describes one callable capability.
type Skill struct {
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
	HumanPrompt string
}
