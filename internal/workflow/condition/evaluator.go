// Package condition evaluates If/Else cases against workflow variables.
package condition

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	agentdsldto "ontofly/internal/agentdsl/dto"
	"ontofly/internal/workflow/variables"
)

// Result is retained in the node trace for debugging.
type Result struct {
	Selector []string `json:"selector"`
	Operator string   `json:"operator"`
	Actual   any      `json:"actual"`
	Expected any      `json:"expected,omitempty"`
	Matched  bool     `json:"matched"`
}

// EvaluateCase applies short-circuit and/or semantics.
func EvaluateCase(ctx *variables.Context, conditionCase agentdsldto.ConditionCase) (bool, []Result, error) {
	logical := conditionCase.LogicalOperator
	if logical == "" {
		logical = "and"
	}
	results := make([]Result, 0, len(conditionCase.Conditions))
	for _, item := range conditionCase.Conditions {
		actual, err := ctx.Resolve(variables.Selector(item.Selector))
		if err != nil && item.Operator != "not exists" && item.Operator != "not_exists" {
			return false, results, err
		}
		var expected any = item.Value
		if len(item.ValueSelector) > 0 {
			expected, err = ctx.Resolve(variables.Selector(item.ValueSelector))
			if err != nil {
				return false, results, err
			}
		}
		matched, err := Compare(actual, expected, item.Operator, err == nil)
		if err != nil {
			return false, results, err
		}
		results = append(results, Result{
			Selector: []string(item.Selector), Operator: item.Operator,
			Actual: actual, Expected: expected, Matched: matched,
		})
		if logical == "and" && !matched {
			return false, results, nil
		}
		if logical == "or" && matched {
			return true, results, nil
		}
	}
	return logical == "and", results, nil
}

// Compare supports the PortAI operator spellings plus API-friendly aliases.
func Compare(actual, expected any, operator string, exists bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(operator)) {
	case "exists":
		return exists && actual != nil, nil
	case "not exists", "not_exists":
		return !exists || actual == nil, nil
	case "empty", "is_empty":
		return isEmpty(actual), nil
	case "not empty", "is_not_empty":
		return !isEmpty(actual), nil
	case "is", "=", "==", "equals":
		return equal(actual, expected), nil
	case "is not", "!=", "≠", "not_equals":
		return !equal(actual, expected), nil
	case "contains":
		return contains(actual, expected), nil
	case "not contains", "not_contains":
		return !contains(actual, expected), nil
	case "all of", "all_of":
		return allOf(actual, expected), nil
	case "start with", "starts_with":
		left, lok := actual.(string)
		right, rok := expected.(string)
		return lok && rok && strings.HasPrefix(left, right), nil
	case "end with", "ends_with":
		left, lok := actual.(string)
		right, rok := expected.(string)
		return lok && rok && strings.HasSuffix(left, right), nil
	case ">", "greater_than":
		return ordered(actual, expected, func(a, b float64) bool { return a > b })
	case "<", "less_than":
		return ordered(actual, expected, func(a, b float64) bool { return a < b })
	case ">=", "≥", "greater_or_equal":
		return ordered(actual, expected, func(a, b float64) bool { return a >= b })
	case "<=", "≤", "less_or_equal":
		return ordered(actual, expected, func(a, b float64) bool { return a <= b })
	default:
		return false, fmt.Errorf("unsupported comparison operator %q", operator)
	}
}

func equal(left, right any) bool {
	if a, ok := number(left); ok {
		if b, ok := number(right); ok {
			return a == b
		}
	}
	return reflect.DeepEqual(left, right)
}

func ordered(left, right any, compare func(float64, float64) bool) (bool, error) {
	a, aok := number(left)
	b, bok := number(right)
	if !aok || !bok {
		return false, fmt.Errorf("ordered comparison requires numbers, got %T and %T", left, right)
	}
	return compare(a, b), nil
}

func number(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		result, err := typed.Float64()
		return result, err == nil
	case string:
		result, err := strconv.ParseFloat(typed, 64)
		return result, err == nil
	default:
		return 0, false
	}
}

func contains(container, expected any) bool {
	switch typed := container.(type) {
	case string:
		value, ok := expected.(string)
		return ok && strings.Contains(typed, value)
	case []any:
		for _, value := range typed {
			if equal(value, expected) {
				return true
			}
		}
	case map[string]any:
		key, ok := expected.(string)
		_, found := typed[key]
		return ok && found
	}
	return false
}

func allOf(container, expected any) bool {
	items, ok := expected.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if !contains(container, item) {
			return false
		}
	}
	return true
}

func isEmpty(value any) bool {
	if value == nil {
		return true
	}
	switch typed := value.(type) {
	case string:
		return typed == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return false
}
