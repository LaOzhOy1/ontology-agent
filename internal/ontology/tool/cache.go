package tool

import (
	"sort"
	"strings"
	"sync"

	ontologymodel "ontofly/internal/ontology/model"
)

// CatalogCache stores immutable, rule-enhanced catalogs shared by the
// ontology MCP tools. Ingest and rule mutations explicitly invalidate it.
type CatalogCache struct {
	mu      sync.RWMutex
	entries map[string]*ontologymodel.CapabilityCatalog
}

// NewCatalogCache creates an empty runtime catalog cache.
func NewCatalogCache() *CatalogCache {
	return &CatalogCache{entries: map[string]*ontologymodel.CapabilityCatalog{}}
}

func (c *CatalogCache) get(key string) (*ontologymodel.CapabilityCatalog, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	catalog, ok := c.entries[key]
	return catalog, ok
}

func (c *CatalogCache) put(key string, catalog *ontologymodel.CapabilityCatalog) {
	if c == nil || catalog == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = catalog
}

// InvalidateOntology evicts every mapping selection for one ontology version.
func (c *CatalogCache) InvalidateOntology(namespace, ontologyID, version string) {
	if c == nil {
		return
	}
	prefix := catalogCachePrefix(namespace, ontologyID, version)
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if strings.HasPrefix(key, prefix) {
			delete(c.entries, key)
		}
	}
}

// InvalidateAll evicts every entry after a rule mutation.
func (c *CatalogCache) InvalidateAll() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[string]*ontologymodel.CapabilityCatalog{}
}

func catalogCacheKey(namespace, ontologyID, version string, mappingIDs []string) string {
	seen := make(map[string]bool, len(mappingIDs))
	ids := make([]string, 0, len(mappingIDs))
	for _, id := range mappingIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return catalogCachePrefix(namespace, ontologyID, version) + strings.Join(ids, "\x00")
}

func catalogCachePrefix(namespace, ontologyID, version string) string {
	namespace = defaultCatalogPart(namespace, "default")
	ontologyID = strings.TrimSpace(ontologyID)
	version = defaultCatalogPart(version, "1")
	return strings.Join([]string{namespace, ontologyID, version, ""}, "\x00")
}

func defaultCatalogPart(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}
