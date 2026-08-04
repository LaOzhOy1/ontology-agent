package variables

import "testing"

func TestResolveStructuredValues(t *testing.T) {
	ctx := NewContext(map[string]any{"name": "input"}, map[string]any{
		"code_1": map[string]any{
			"profile": map[string]any{"name": "Alice"},
			"tags":    []any{"vip", "active"},
		},
	})

	value, err := ctx.Resolve(Selector{"code_1", "profile", "name"})
	if err != nil || value != "Alice" {
		t.Fatalf("Resolve() = %#v, %v", value, err)
	}
	value, err = ctx.Resolve(Selector{"code_1", "tags", "1"})
	if err != nil || value != "active" {
		t.Fatalf("Resolve() list = %#v, %v", value, err)
	}
	value, err = ctx.Resolve(Selector{"sys", "input", "name"})
	if err != nil || value != "input" {
		t.Fatalf("Resolve() sys input = %#v, %v", value, err)
	}
}

func TestContextSnapshotDoesNotObserveNewNamespaces(t *testing.T) {
	outputs := map[string]any{"a": "done"}
	ctx := NewContext(nil, outputs)
	outputs["b"] = "late"
	if _, err := ctx.Resolve(Selector{"b"}); err == nil {
		t.Fatal("snapshot observed a namespace added after creation")
	}
}
