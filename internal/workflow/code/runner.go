// Package code executes Code node programs behind a replaceable runner
// interface. The built-in Goja runner is intended for local development; a
// production deployment can replace it with a remote OCI sandbox runner.
package code

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

const (
	maxOutputBytes = 1 << 20
	maxDepth       = 32
	maxCollection  = 10000
	maxLogBytes    = 64 << 10
)

// Request is one sandbox execution request.
type Request struct {
	Language string
	Source   string
	Inputs   map[string]any
}

// Result contains the JSON-compatible return value and captured console output.
type Result struct {
	Value  any
	Stdout string
}

// Runner is the security boundary used by workflow execution.
type Runner interface {
	Execute(ctx context.Context, request Request) (Result, error)
}

// GojaRunner executes ECMAScript without exposing filesystem, network,
// process, require, or environment-variable APIs.
type GojaRunner struct{}

func NewGojaRunner() *GojaRunner { return &GojaRunner{} }

func (r *GojaRunner) Execute(ctx context.Context, request Request) (Result, error) {
	if request.Language != "javascript" && request.Language != "nodejs" {
		return Result{}, fmt.Errorf("unsupported code language %q", request.Language)
	}
	vm := goja.New()
	var stdout strings.Builder
	var stdoutMu sync.Mutex
	console := vm.NewObject()
	if err := console.Set("log", func(call goja.FunctionCall) goja.Value {
		parts := make([]string, 0, len(call.Arguments))
		for _, argument := range call.Arguments {
			parts = append(parts, fmt.Sprint(argument.Export()))
		}
		stdoutMu.Lock()
		defer stdoutMu.Unlock()
		if stdout.Len() < maxLogBytes {
			line := strings.Join(parts, " ") + "\n"
			remaining := maxLogBytes - stdout.Len()
			if len(line) > remaining {
				line = line[:remaining]
			}
			stdout.WriteString(line)
		}
		return goja.Undefined()
	}); err != nil {
		return Result{}, fmt.Errorf("configure console: %w", err)
	}
	if err := vm.Set("console", console); err != nil {
		return Result{}, fmt.Errorf("configure runtime: %w", err)
	}

	type execution struct {
		value any
		err   error
	}
	done := make(chan execution, 1)
	go func() {
		program := request.Source + "\n;typeof main === 'function' ? main : undefined"
		mainValue, err := vm.RunString(program)
		if err != nil {
			done <- execution{err: fmt.Errorf("evaluate code: %w", err)}
			return
		}
		main, ok := goja.AssertFunction(mainValue)
		if !ok {
			done <- execution{err: fmt.Errorf("code must define function main(inputs)")}
			return
		}
		value, err := main(goja.Undefined(), vm.ToValue(request.Inputs))
		if err != nil {
			done <- execution{err: fmt.Errorf("call main: %w", err)}
			return
		}
		done <- execution{value: value.Export()}
	}()

	var executed execution
	select {
	case <-ctx.Done():
		vm.Interrupt(ctx.Err())
		executed = <-done
		if executed.err == nil {
			executed.err = ctx.Err()
		}
	case executed = <-done:
	}
	if executed.err != nil {
		return Result{}, executed.err
	}
	normalized, err := normalizeJSONValue(executed.value)
	if err != nil {
		return Result{}, err
	}
	stdoutMu.Lock()
	captured := stdout.String()
	stdoutMu.Unlock()
	return Result{Value: normalized, Stdout: captured}, nil
}

func normalizeJSONValue(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("code result is not JSON-compatible: %w", err)
	}
	if len(data) > maxOutputBytes {
		return nil, fmt.Errorf("code result exceeds %d bytes", maxOutputBytes)
	}
	var normalized any
	if err := json.Unmarshal(data, &normalized); err != nil {
		return nil, fmt.Errorf("decode code result: %w", err)
	}
	if err := validateLimits(normalized, 0); err != nil {
		return nil, err
	}
	return normalized, nil
}

func validateLimits(value any, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("code result depth exceeds %d", maxDepth)
	}
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) > maxCollection {
			return fmt.Errorf("code result map exceeds %d keys", maxCollection)
		}
		for _, child := range typed {
			if err := validateLimits(child, depth+1); err != nil {
				return err
			}
		}
	case []any:
		if len(typed) > maxCollection {
			return fmt.Errorf("code result list exceeds %d items", maxCollection)
		}
		for _, child := range typed {
			if err := validateLimits(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
