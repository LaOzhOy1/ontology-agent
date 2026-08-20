// Package model defines the business rule records applied on top of a
// compiled capability catalog at runtime.
package model

import "time"

// RuleType identifies the kind of catalog mutation a rule performs.
type RuleType string

// Narrowing rule types restrict the compiled catalog. They always run after
// extension rules so their result cannot be overridden.
const (
	RuleTypeHideCapability RuleType = "hide_capability"
	RuleTypeHideProjection RuleType = "hide_projection"
	RuleTypeHidePath       RuleType = "hide_path"
	RuleTypeRejectPath     RuleType = "reject_path"
	RuleTypeForbidFilter   RuleType = "forbid_filter"
	RuleTypeInjectFilter   RuleType = "inject_filter"
)

// Extension rule types enrich the compiled catalog. They always run before
// narrowing rules.
const (
	RuleTypeAddProjection      RuleType = "add_projection"
	RuleTypeAddPath            RuleType = "add_path"
	RuleTypeOverrideConstraint RuleType = "override_constraint"
	RuleTypeAllowPath          RuleType = "allow_path"
)

// RuleStatus indicates whether a rule currently takes effect.
type RuleStatus string

const (
	RuleStatusActive   RuleStatus = "active"
	RuleStatusInactive RuleStatus = "inactive"
)

// Rule is one business rule stored independently of any ontology version.
// TargetIRIs match class or predicate URIs; TargetIDs match capability or
// path IDs. Config carries rule-type-specific parameters (see spec 5.3).
type Rule struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Type        RuleType       `json:"type"`
	Status      RuleStatus     `json:"status"`
	Priority    int            `json:"priority"` // higher values apply first
	OntologyID  string         `json:"ontology_id,omitempty"`
	TargetIRIs  []string       `json:"target_iris,omitempty"`
	TargetIDs   []string       `json:"target_ids,omitempty"`
	Config      map[string]any `json:"config,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// AppliedRuleEntry is the audit record of one rule that was applied to a
// catalog. For hide-type rules Affected holds the hidden URIs (not IDs) so
// the SPARQL validator can enforce a blacklist.
type AppliedRuleEntry struct {
	RuleID   string   `json:"rule_id"`
	RuleName string   `json:"rule_name"`
	Type     RuleType `json:"type"`
	Affected []string `json:"affected,omitempty"`
}
