package service

import (
	"context"
	"fmt"

	"ontofly/internal/ontology/model"
)

// OntologyLookup is the minimal interface for checking ontology existence.
type OntologyLookup interface {
	Get(ctx context.Context, namespace, ontologyID, version string) (*model.Record, error)
}

// OntologyRegistryValidator validates ontology bindings against the registry.
type OntologyRegistryValidator struct {
	lookup OntologyLookup
}

// NewOntologyRegistryValidator creates a validator backed by the ontology registry.
func NewOntologyRegistryValidator(lookup OntologyLookup) *OntologyRegistryValidator {
	return &OntologyRegistryValidator{lookup: lookup}
}

// ValidateOntologyBinding checks that the ontology exists and is published.
func (v *OntologyRegistryValidator) ValidateOntologyBinding(ctx context.Context, ontologyID, version string) error {
	if version == "" {
		version = "1"
	}
	record, err := v.lookup.Get(ctx, "default", ontologyID, version)
	if err != nil {
		return fmt.Errorf("ontology_binding: failed to look up ontology %q version %q: %w", ontologyID, version, err)
	}
	if record == nil {
		return fmt.Errorf("ontology_binding: ontology %q version %q does not exist in the registry", ontologyID, version)
	}
	if record.Status != "published" {
		return fmt.Errorf("ontology_binding: ontology %q version %q is not published (status: %s)", ontologyID, version, record.Status)
	}
	return nil
}
