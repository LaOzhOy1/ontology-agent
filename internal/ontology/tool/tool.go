// Package tool implements the ontology service MCP tools:
// get_query_context, validate_sparql, and execute_sparql. All three share the
// same catalog pipeline: load the compiled capability catalog, apply business
// rules through the rule engine, then narrow it to the selected mappings.
package tool

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ontofly/internal/mcpserver"
	ontologymodel "ontofly/internal/ontology/model"
	ontologyquery "ontofly/internal/ontology/query"
	ruleengine "ontofly/internal/rule/engine"
	rulemodel "ontofly/internal/rule/model"
)

// CatalogLoader resolves the compiled capability catalog of one published
// ontology version. It is satisfied by *ontology/service.Service.
type CatalogLoader interface {
	GetCapabilities(ctx context.Context, namespace, ontologyID, version string) (*ontologymodel.CapabilityCatalog, error)
}

// Deps carries the shared dependencies of the ontology tools.
type Deps struct {
	Loader CatalogLoader
	Rules  ruleengine.ActiveRuleLister
	Ontop  *ontologyquery.OntopClient
	Cache  *CatalogCache
}

// loadCatalog runs the shared catalog pipeline: load the published catalog,
// apply active business rules, and (when mappingIDs is non-empty) narrow it
// to capabilities contributed by the selected triples maps.
//
// mapping_ids v1 semantics: a catalog is compiled from a single mapping
// document per ontology version, so no per-mapping-file ID exists. The only
// mapping-scoped identifier on compiled entries is the R2RML triples map ID,
// therefore mapping_ids is matched against QueryCapability.TriplesMapID (and
// QueryPath.TriplesMapID/ParentTriplesMap).
func (d Deps) loadCatalog(ctx context.Context, ontologyID, version string, mappingIDs []string) (*ontologymodel.CapabilityCatalog, error) {
	ontologyID = strings.TrimSpace(ontologyID)
	if ontologyID == "" {
		return nil, fmt.Errorf("ontology_id is required")
	}
	key := catalogCacheKey("default", ontologyID, version, mappingIDs)
	if catalog, ok := d.Cache.get(key); ok {
		return catalog, nil
	}
	catalog, err := d.Loader.GetCapabilities(ctx, "default", ontologyID, strings.TrimSpace(version))
	if err != nil {
		return nil, fmt.Errorf("load capability catalog: %w", err)
	}
	tracker := &ruleLoadTracker{delegate: d.Rules}
	catalog = ruleengine.EnhanceCatalog(ctx, catalog, tracker)
	if len(mappingIDs) > 0 {
		catalog = filterCatalogByMappings(catalog, mappingIDs)
	}
	if tracker.err == nil {
		d.Cache.put(key, catalog)
	}
	return catalog, nil
}

type ruleLoadTracker struct {
	delegate ruleengine.ActiveRuleLister
	err      error
}

func (l *ruleLoadTracker) ListActive(ctx context.Context) ([]rulemodel.Rule, error) {
	if l.delegate == nil {
		return nil, nil
	}
	rules, err := l.delegate.ListActive(ctx)
	l.err = err
	return rules, err
}

// filterCatalogByMappings returns a copy of catalog narrowed to capabilities
// whose triples map is in mappingIDs, plus the query paths that touch the
// selected maps. Terms are kept whole because search scoring and validation
// need the full vocabulary; the AppliedRules audit trail is preserved so the
// blacklist stays in force.
func filterCatalogByMappings(catalog *ontologymodel.CapabilityCatalog, mappingIDs []string) *ontologymodel.CapabilityCatalog {
	selected := map[string]bool{}
	for _, id := range mappingIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			selected[trimmed] = true
		}
	}
	if len(selected) == 0 {
		return catalog
	}
	filtered := *catalog
	filtered.Capabilities = []ontologymodel.QueryCapability{}
	for _, capability := range catalog.Capabilities {
		if selected[capability.TriplesMapID] {
			filtered.Capabilities = append(filtered.Capabilities, capability)
		}
	}
	filtered.QueryPaths = []ontologymodel.QueryPath{}
	for _, path := range catalog.QueryPaths {
		if selected[path.TriplesMapID] || selected[path.ParentTriplesMap] {
			filtered.QueryPaths = append(filtered.QueryPaths, path)
		}
	}
	return &filtered
}

// stringArgument reads a trimmed string argument.
func stringArgument(arguments map[string]any, name string) string {
	value, _ := arguments[name].(string)
	return strings.TrimSpace(value)
}

// stringListArgument reads a string array argument, tolerating single strings.
func stringListArgument(arguments map[string]any, name string) []string {
	switch value := arguments[name].(type) {
	case []any:
		result := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
				result = append(result, strings.TrimSpace(text))
			}
		}
		return result
	case []string:
		return value
	case string:
		if strings.TrimSpace(value) != "" {
			return []string{strings.TrimSpace(value)}
		}
	}
	return nil
}

// findCapability returns the catalog entry with the given ID, or nil.
func findCapability(catalog *ontologymodel.CapabilityCatalog, capabilityID string) *ontologymodel.QueryCapability {
	for index := range catalog.Capabilities {
		if catalog.Capabilities[index].ID == capabilityID {
			return &catalog.Capabilities[index]
		}
	}
	return nil
}

// forbiddenPredicates returns the sorted URIs hidden by hide-type business
// rules recorded in the enhanced catalog.
func forbiddenPredicates(catalog *ontologymodel.CapabilityCatalog) []string {
	hidden := ontologyquery.HiddenRuleIRIs(catalog)
	result := make([]string, 0, len(hidden))
	for uri := range hidden {
		result = append(result, uri)
	}
	sort.Strings(result)
	return result
}

// objectSchema builds a JSON Schema object definition.
func objectSchema(properties map[string]any, required ...string) map[string]any {
	result := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		result["required"] = required
	}
	return result
}

var _ mcpserver.Tool = (*QueryContextTool)(nil)
var _ mcpserver.Tool = (*ValidateSPARQLTool)(nil)
var _ mcpserver.Tool = (*ExecuteSPARQLTool)(nil)
