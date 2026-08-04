// Package dto defines Skill transfer objects.
package dto

// Skill describes one callable capability for agent runtime use.
type Skill struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// DispatchRequest asks the dispatcher to execute a Skill.
type DispatchRequest struct {
	AllowedSkillIDs []string
	Name            string
	Arguments       map[string]any
}

// DispatchResponse contains a Skill execution result.
type DispatchResponse struct {
	Content     string `json:"content"`
	Data        any    `json:"data,omitempty"`
	NeedsHuman  bool   `json:"needs_human,omitempty"`
	HumanPrompt string `json:"human_prompt,omitempty"`
}
