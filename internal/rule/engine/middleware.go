package engine

import (
	"context"

	ontologymodel "ontofly/internal/ontology/model"
	"ontofly/internal/rule/model"
)

// ActiveRuleLister is the minimal storage contract EnhanceCatalog needs. It
// is satisfied by *repo.FileRepository; defining it locally keeps the engine
// package free of any dependency on the rule repo package.
type ActiveRuleLister interface {
	ListActive(ctx context.Context) ([]model.Rule, error)
}

// EnhanceCatalog is the single public entry point of the rule engine. Every
// code path that builds a runtime context must call it so handlers always
// receive the rule-enhanced catalog. On nil catalog, nil lister, lister
// errors, or an empty active rule set it returns the catalog unchanged.
func EnhanceCatalog(ctx context.Context, catalog *ontologymodel.CapabilityCatalog, lister ActiveRuleLister) *ontologymodel.CapabilityCatalog {
	if catalog == nil || lister == nil {
		return catalog
	}
	rules, err := lister.ListActive(ctx)
	if err != nil || len(rules) == 0 {
		return catalog
	}
	return ApplyRules(catalog, rules)
}
