// Package dto defines Skill transfer objects.
package dto

import ontologymodel "ontofly/internal/ontology/model"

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
	Runtime         RuntimeContext
}

// RuntimeContext carries trusted per-run resources. Tool arguments come from
// the model; these values come from the published Agent definition instead.
type RuntimeContext struct {
	AgentID               string
	SessionID             string
	SemanticBundleID      string
	SemanticBundleVersion string
	Ontology              *OntologyDocument
	Mapping               *OntologyDocument
	Capabilities          *ontologymodel.CapabilityCatalog
}

// OntologyDocument is one integrity-tagged Turtle artifact bound to an Agent.
type OntologyDocument struct {
	FileName string
	Content  string
	SHA256   string
}

// DispatchResponse contains a Skill execution result.
type DispatchResponse struct {
	Content      string        `json:"content"`
	Data         any           `json:"data,omitempty"`
	NeedsHuman   bool          `json:"needs_human,omitempty"`
	HumanPrompt  string        `json:"human_prompt,omitempty"`
	HumanOptions []HumanOption `json:"options,omitempty"`
}

type HumanOption struct {
	ID             string `json:"id"`
	Label          string `json:"label"`
	Value          any    `json:"value,omitempty"`
	AllowTextInput bool   `json:"allow_text_input,omitempty"`
}
