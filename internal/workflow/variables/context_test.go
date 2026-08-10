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

func TestResolveChatNamespace(t *testing.T) {
	ctx := NewContextWithChat(nil, nil, map[string]any{
		"current_symbol": "00700.HK",
		"profile":        map[string]any{"market": "HK"},
	})

	value, err := ctx.Resolve(Selector{"chat", "current_symbol"})
	if err != nil || value != "00700.HK" {
		t.Fatalf("Resolve() chat = %#v, %v", value, err)
	}
	value, err = ctx.Resolve(Selector{"chat", "profile", "market"})
	if err != nil || value != "HK" {
		t.Fatalf("Resolve() chat nested = %#v, %v", value, err)
	}
	if _, err := ctx.Resolve(Selector{"chat", "missing"}); err == nil {
		t.Fatal("Resolve() of missing chat variable should error")
	}
}

func TestResolveEnvNamespace(t *testing.T) {
	ctx := NewContextWithPools(nil, nil, nil, map[string]any{
		"region": "HK",
		"limits": map[string]any{"rpm": float64(60)},
	})
	value, err := ctx.Resolve(Selector{"env", "region"})
	if err != nil || value != "HK" {
		t.Fatalf("Resolve() env = %#v, %v", value, err)
	}
	value, err = ctx.Resolve(Selector{"env", "limits", "rpm"})
	if err != nil || value != float64(60) {
		t.Fatalf("Resolve() env nested = %#v, %v", value, err)
	}
	if _, err := ctx.Resolve(Selector{"env", "missing"}); err == nil {
		t.Fatal("Resolve() of missing env variable should error")
	}
}

func TestChatSnapshotIsIsolated(t *testing.T) {
	chat := map[string]any{"a": "one"}
	ctx := NewContextWithChat(nil, nil, chat)
	chat["a"] = "two"
	value, err := ctx.Resolve(Selector{"chat", "a"})
	if err != nil || value != "one" {
		t.Fatalf("chat snapshot mutated after creation: %#v, %v", value, err)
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
