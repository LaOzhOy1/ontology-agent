package code

import (
	"context"
	"testing"
	"time"
)

func TestGojaRunnerReturnsNestedJSONValues(t *testing.T) {
	runner := NewGojaRunner()
	result, err := runner.Execute(context.Background(), Request{
		Language: "javascript",
		Source: `function main(inputs) {
  console.log("normalizing", inputs.name);
  return { profile: { name: inputs.name.trim() }, tags: ["vip", "active"], ok: true };
}`,
		Inputs: map[string]any{"name": " Alice "},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	output, ok := result.Value.(map[string]any)
	if !ok || output["ok"] != true {
		t.Fatalf("output = %#v", result.Value)
	}
	if result.Stdout == "" {
		t.Fatal("stdout was not captured")
	}
}

func TestGojaRunnerInterruptsInfiniteLoop(t *testing.T) {
	runner := NewGojaRunner()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := runner.Execute(ctx, Request{
		Language: "javascript",
		Source:   `function main() { while (true) {} }`,
	})
	if err == nil {
		t.Fatal("Execute() error = nil, want timeout")
	}
}
