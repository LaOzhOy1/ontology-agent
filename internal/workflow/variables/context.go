// Package variables provides the run-scoped workflow variable pool.
package variables

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
)

// Selector is a structured path. Dotted strings are deliberately not used so
// map keys containing dots remain addressable.
type Selector []string

// Context is an immutable-at-read view of one workflow run. Each node writes
// only its own namespace; the scheduler merges completed wave outputs. The
// reserved "chat" namespace exposes conversation variables that persist across
// runs of the same session.
type Context struct {
	initialInput any
	nodeOutputs  map[string]any
	chatVars     map[string]any
	envVars      map[string]any
}

// NewContext clones the namespace map so parallel nodes read a stable snapshot.
func NewContext(initialInput any, nodeOutputs map[string]any) *Context {
	return newContext(initialInput, nodeOutputs, nil, nil)
}

// NewContextWithChat builds a context that also resolves the reserved "chat"
// namespace against the supplied conversation variables.
func NewContextWithChat(initialInput any, nodeOutputs map[string]any, chatVars map[string]any) *Context {
	return newContext(initialInput, nodeOutputs, chatVars, nil)
}

// NewContextWithPools builds a context resolving the reserved "chat" and "env"
// namespaces in addition to node outputs and sys.input.
func NewContextWithPools(initialInput any, nodeOutputs, chatVars, envVars map[string]any) *Context {
	return newContext(initialInput, nodeOutputs, chatVars, envVars)
}

func newContext(initialInput any, nodeOutputs, chatVars, envVars map[string]any) *Context {
	return &Context{
		initialInput: initialInput,
		nodeOutputs:  cloneMap(nodeOutputs),
		chatVars:     cloneMap(chatVars),
		envVars:      cloneMap(envVars),
	}
}

func cloneMap(source map[string]any) map[string]any {
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

// WithNamespace returns a copy with one additional or replaced namespace.
func (c *Context) WithNamespace(name string, value any) *Context {
	next := newContext(c.initialInput, c.nodeOutputs, c.chatVars, c.envVars)
	next.nodeOutputs[name] = value
	return next
}

// Outputs returns a shallow copy of all node namespaces.
func (c *Context) Outputs() map[string]any {
	result := make(map[string]any, len(c.nodeOutputs))
	for key, value := range c.nodeOutputs {
		result[key] = value
	}
	return result
}

// Resolve reads a selector. The reserved sys.input/sys.query namespaces address
// the initial workflow input; all other roots are node ids.
func (c *Context) Resolve(selector Selector) (any, error) {
	if len(selector) == 0 {
		return nil, fmt.Errorf("variable selector is empty")
	}
	var current any
	path := selector[1:]
	if selector[0] == "sys" {
		if len(selector) < 2 || (selector[1] != "input" && selector[1] != "query") {
			return nil, fmt.Errorf("unsupported system selector %v", []string(selector))
		}
		current = c.initialInput
		path = selector[2:]
	} else if selector[0] == "chat" {
		if len(selector) < 2 {
			return nil, fmt.Errorf("chat selector requires a variable name")
		}
		value, ok := c.chatVars[selector[1]]
		if !ok {
			return nil, fmt.Errorf("chat variable %q not found", selector[1])
		}
		current = value
		path = selector[2:]
	} else if selector[0] == "env" {
		if len(selector) < 2 {
			return nil, fmt.Errorf("env selector requires a variable name")
		}
		value, ok := c.envVars[selector[1]]
		if !ok {
			return nil, fmt.Errorf("env variable %q not found", selector[1])
		}
		current = value
		path = selector[2:]
	} else {
		var ok bool
		current, ok = c.nodeOutputs[selector[0]]
		if !ok {
			return nil, fmt.Errorf("variable namespace %q not found", selector[0])
		}
		// Compatibility with trigger.input.foo while trigger output remains the
		// raw input for existing linear workflows.
		if len(path) > 0 && path[0] == "input" && reflect.DeepEqual(current, c.initialInput) {
			path = path[1:]
		}
	}

	for _, segment := range path {
		var err error
		current, err = resolveSegment(current, segment)
		if err != nil {
			return nil, fmt.Errorf("resolve selector %v: %w", []string(selector), err)
		}
	}
	return current, nil
}

func resolveSegment(value any, segment string) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		next, ok := typed[segment]
		if !ok {
			return nil, fmt.Errorf("map key %q not found", segment)
		}
		return next, nil
	case []any:
		index, err := strconv.Atoi(segment)
		if err != nil || index < 0 || index >= len(typed) {
			return nil, fmt.Errorf("list index %q is invalid", segment)
		}
		return typed[index], nil
	default:
		// Values created by Go code can contain typed maps/slices. A JSON round
		// trip normalizes them without making callers care about concrete types.
		data, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("cannot traverse %T", value)
		}
		var normalized any
		if err := json.Unmarshal(data, &normalized); err != nil {
			return nil, fmt.Errorf("cannot traverse %T", value)
		}
		if reflect.DeepEqual(normalized, value) {
			return nil, fmt.Errorf("cannot traverse %T", value)
		}
		return resolveSegment(normalized, segment)
	}
}
