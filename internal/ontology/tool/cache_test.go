package tool

import (
	"context"
	"errors"
	"testing"

	ontologymodel "ontofly/internal/ontology/model"
	rulemodel "ontofly/internal/rule/model"
)

type countingCatalogLoader struct {
	calls int
}

func (l *countingCatalogLoader) GetCapabilities(context.Context, string, string, string) (*ontologymodel.CapabilityCatalog, error) {
	l.calls++
	return testCatalog(), nil
}

type countingRuleLister struct {
	calls int
	err   error
}

func (l *countingRuleLister) ListActive(context.Context) ([]rulemodel.Rule, error) {
	l.calls++
	return nil, l.err
}

func TestLoadCatalogDoesNotCacheRuleReadFailure(t *testing.T) {
	loader := &countingCatalogLoader{}
	rules := &countingRuleLister{err: errors.New("rules unavailable")}
	deps := Deps{Loader: loader, Rules: rules, Cache: NewCatalogCache()}

	for range 2 {
		if _, err := deps.loadCatalog(context.Background(), "enterprise", "1", nil); err != nil {
			t.Fatalf("loadCatalog returned error: %v", err)
		}
	}
	if loader.calls != 2 || rules.calls != 2 {
		t.Fatalf("loader/rules calls = %d/%d, want 2/2 after transient rule errors", loader.calls, rules.calls)
	}
}

func TestLoadCatalogCachesSortedMappingSelection(t *testing.T) {
	loader := &countingCatalogLoader{}
	rules := &countingRuleLister{}
	deps := Deps{Loader: loader, Rules: rules, Cache: NewCatalogCache()}

	first, err := deps.loadCatalog(context.Background(), "enterprise", "1", []string{"map:branch", "map:enterprise"})
	if err != nil {
		t.Fatalf("first load: %v", err)
	}
	second, err := deps.loadCatalog(context.Background(), "enterprise", "1", []string{"map:enterprise", "map:branch"})
	if err != nil {
		t.Fatalf("second load: %v", err)
	}
	if first != second {
		t.Fatal("equivalent mapping selections did not reuse the cached catalog")
	}
	if loader.calls != 1 || rules.calls != 1 {
		t.Fatalf("loader/rules calls = %d/%d, want 1/1", loader.calls, rules.calls)
	}
}

func TestCatalogCacheInvalidation(t *testing.T) {
	cache := NewCatalogCache()
	firstKey := catalogCacheKey("default", "enterprise", "1", []string{"map:a"})
	secondKey := catalogCacheKey("default", "enterprise", "2", []string{"map:a"})
	cache.put(firstKey, testCatalog())
	cache.put(secondKey, testCatalog())

	cache.InvalidateOntology("default", "enterprise", "1")
	if _, ok := cache.get(firstKey); ok {
		t.Fatal("ontology version entry was not invalidated")
	}
	if _, ok := cache.get(secondKey); !ok {
		t.Fatal("different ontology version was invalidated")
	}

	cache.InvalidateAll()
	if _, ok := cache.get(secondKey); ok {
		t.Fatal("rule invalidation did not clear the cache")
	}
}
