// Package model defines ontology registry and ingest records.
package model

import "time"

const (
	StatusIngesting = "ingesting"
	StatusPublished = "published"
	StatusFailed    = "failed"
)

// TTLFile is one integrity-tagged Turtle artifact.
type TTLFile struct {
	FileName  string `json:"file_name"`
	MediaType string `json:"media_type"`
	Content   string `json:"content,omitempty"`
	SHA256    string `json:"sha256"`
}

// Record is the durable ontology registry row for one published version.
type Record struct {
	Namespace              string    `json:"namespace"`
	OntologyID             string    `json:"ontology_id"`
	URI                    string    `json:"uri"`
	Version                string    `json:"version"`
	Title                  string    `json:"title"`
	Description            string    `json:"description,omitempty"`
	OntologyType           string    `json:"ontology_type"`
	Status                 string    `json:"status"`
	ParseStatus            string    `json:"parse_status"`
	GraphURI               string    `json:"graph_uri,omitempty"`
	EmbeddingIndex         string    `json:"embedding_index,omitempty"`
	EmbeddingModelID       string    `json:"embedding_model_id,omitempty"`
	ClassCount             int       `json:"class_count"`
	MappedClassCount       int       `json:"mapped_class_count"`
	PropertyCount          int       `json:"property_count"`
	AxiomCount             int       `json:"axiom_count"`
	EmbeddingCount         int       `json:"embedding_count"`
	CapabilityCount        int       `json:"capability_count"`
	MappingBindingCount    int       `json:"mapping_binding_count"`
	QueryPathCount         int       `json:"query_path_count"`
	StrippedMarkerCount    int       `json:"stripped_is_mapped_count"`
	OntologyFileName       string    `json:"ontology_file_name"`
	UploadedOntologySHA256 string    `json:"uploaded_ontology_sha256"`
	OntologySHA256         string    `json:"ontology_sha256"`
	MappingFileName        string    `json:"mapping_file_name"`
	MappingSHA256          string    `json:"mapping_sha256"`
	CapabilitySHA256       string    `json:"capability_sha256,omitempty"`
	ArtifactPath           string    `json:"artifact_path,omitempty"`
	Error                  string    `json:"error,omitempty"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// ArtifactBundle is the trusted, server-produced artifact pair used by agents.
type ArtifactBundle struct {
	Namespace    string             `json:"namespace"`
	OntologyID   string             `json:"ontology_id"`
	Version      string             `json:"version"`
	Ontology     TTLFile            `json:"ontology"`
	Mapping      TTLFile            `json:"mapping"`
	Capabilities *CapabilityCatalog `json:"capabilities,omitempty"`
}

// CapabilityCatalog is the deterministic internal projection compiled from
// one ontology and R2RML version. Runtime skills consume this structure rather
// than asking a model to infer queryability from raw Turtle.
type CapabilityCatalog struct {
	SchemaVersion   string             `json:"schema_version"`
	CompilerVersion string             `json:"compiler_version"`
	Namespace       string             `json:"namespace"`
	OntologyID      string             `json:"ontology_id"`
	Version         string             `json:"version"`
	OntologySHA256  string             `json:"ontology_sha256"`
	MappingSHA256   string             `json:"mapping_sha256"`
	Terms           []SemanticTerm     `json:"terms"`
	Mappings        []MappingBinding   `json:"mappings"`
	QueryPaths      []QueryPath        `json:"query_paths"`
	Capabilities    []QueryCapability  `json:"capabilities"`
	AppliedRules    []AppliedRuleEntry `json:"applied_rules,omitempty"`
}

// AppliedRuleEntry is the audit record of one business rule that was applied
// to this catalog at runtime. It is a plain struct (no dependency on the rule
// package) so ontology/model stays import-cycle free. For hide-type rules
// Affected holds the hidden URIs, consumed by the SPARQL validator blacklist.
type AppliedRuleEntry struct {
	RuleID   string   `json:"rule_id"`
	RuleName string   `json:"rule_name"`
	Type     string   `json:"type"`
	Affected []string `json:"affected,omitempty"`
	// Detail carries optional human-readable evidence attached by the rule
	// (e.g. the allow_path config "evidence"), rendered into LLM guidance.
	Detail string `json:"detail,omitempty"`
}

// SemanticTerm is a normalized class or property with the structural facts
// needed for deterministic domain/range and mapping validation.
type SemanticTerm struct {
	URI                  string   `json:"uri"`
	Kind                 string   `json:"kind"`
	Label                string   `json:"label,omitempty"`
	Comment              string   `json:"comment,omitempty"`
	Domains              []string `json:"domains,omitempty"`
	Ranges               []string `json:"ranges,omitempty"`
	SuperClasses         []string `json:"super_classes,omitempty"`
	SuperProperties      []string `json:"super_properties,omitempty"`
	EquivalentClasses    []string `json:"equivalent_classes,omitempty"`
	EquivalentProperties []string `json:"equivalent_properties,omitempty"`
	InverseOf            string   `json:"inverse_of,omitempty"`
	Mapped               bool     `json:"mapped"`
}

// MappingBinding is one normalized R2RML predicate-object binding. Class-only
// TriplesMaps are represented by QueryCapability even when this list is empty.
type MappingBinding struct {
	ID               string          `json:"id"`
	TriplesMapID     string          `json:"triples_map_id"`
	TableName        string          `json:"table_name,omitempty"`
	SubjectTemplate  string          `json:"subject_template,omitempty"`
	ClassURI         string          `json:"class_uri"`
	PredicateURI     string          `json:"predicate_uri"`
	Column           string          `json:"column,omitempty"`
	DatatypeURI      string          `json:"datatype_uri,omitempty"`
	ObjectTemplate   string          `json:"object_template,omitempty"`
	ParentTriplesMap string          `json:"parent_triples_map,omitempty"`
	JoinConditions   []JoinCondition `json:"join_conditions,omitempty"`
}

type JoinCondition struct {
	ChildColumn  string `json:"child_column"`
	ParentColumn string `json:"parent_column"`
}

// QueryPath is an executable object-property edge derived from an R2RML
// parentTriplesMap and its join conditions.
type QueryPath struct {
	ID               string          `json:"id"`
	PredicateURI     string          `json:"predicate_uri"`
	FromClassURI     string          `json:"from_class_uri"`
	ToClassURI       string          `json:"to_class_uri"`
	TriplesMapID     string          `json:"triples_map_id"`
	ParentTriplesMap string          `json:"parent_triples_map"`
	JoinConditions   []JoinCondition `json:"join_conditions"`
	Verified         bool            `json:"verified"`
	Direction        string          `json:"direction,omitempty"`
	InverseOf        string          `json:"inverse_of,omitempty"`
	Issues           []string        `json:"issues,omitempty"`
}

// QueryCapability is one bounded query surface. The model selects a
// capability and parameters; a runtime skill can later render SPARQL from the
// structured class, projections, and paths without inventing predicates.
type QueryCapability struct {
	ID              string                 `json:"id"`
	TriplesMapID    string                 `json:"triples_map_id"`
	SubjectClassURI string                 `json:"subject_class_uri"`
	TableName       string                 `json:"table_name,omitempty"`
	SubjectTemplate string                 `json:"subject_template,omitempty"`
	Parameters      []CapabilityParameter  `json:"parameters,omitempty"`
	Projections     []CapabilityProjection `json:"projections,omitempty"`
	QueryPathIDs    []string               `json:"query_path_ids,omitempty"`
	Verification    CapabilityVerification `json:"verification"`
	// RequiredFilters holds projection URIs that business rules force to be
	// present as filters at query time (inject_filter rule).
	RequiredFilters []string `json:"required_filters,omitempty"`
	// FilterConstraints describes how each required filter must be applied.
	// Keyed by projection URI; populated by inject_filter rules that include
	// an operator config. If a projection URI appears in RequiredFilters but
	// not in FilterConstraints, the operator is unconstrained.
	FilterConstraints map[string]FilterConstraint `json:"filter_constraints,omitempty"`
	// Deprecated marks a capability retired by governance; reserved for
	// future rule types, not set by the current engine.
	Deprecated      bool   `json:"deprecated,omitempty"`
	DeprecateReason string `json:"deprecate_reason,omitempty"`
}

// FilterConstraint describes how a required filter must be applied in SPARQL.
// Populated from the inject_filter rule's config.
type FilterConstraint struct {
	Operator    string `json:"operator"`              // "equals", "contains", "greater_than", etc.
	Description string `json:"description,omitempty"` // human-readable rule description
}

type CapabilityParameter struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	Required bool   `json:"required"`
}

type CapabilityProjection struct {
	Name         string `json:"name"`
	PredicateURI string `json:"predicate_uri"`
	DatatypeURI  string `json:"datatype_uri,omitempty"`
	BindingID    string `json:"binding_id"`
	Filterable   bool   `json:"filterable"`
	// FilterDisabledReason explains why a forbid_filter rule disabled
	// filtering on this projection.
	FilterDisabledReason string `json:"filter_disabled_reason,omitempty"`
}

type CapabilityVerification struct {
	MappingValid     bool     `json:"mapping_valid"`
	DomainRangeValid bool     `json:"domain_range_valid"`
	DataStatus       string   `json:"data_status"`
	Issues           []string `json:"issues,omitempty"`
}

// SearchEntity is one class or property projected into the vector index.
type SearchEntity struct {
	URI            string    `json:"uri"`
	Kind           string    `json:"kind"`
	Label          string    `json:"label,omitempty"`
	Comment        string    `json:"comment,omitempty"`
	OntologyID     string    `json:"ontology_id"`
	Namespace      string    `json:"namespace"`
	Version        string    `json:"version"`
	Mapped         bool      `json:"mapped"`
	Text           string    `json:"text"`
	Vector         []float64 `json:"vector"`
	EmbeddingID    string    `json:"embedding_id"`
	EmbeddingModel string    `json:"embedding_model"`
}
