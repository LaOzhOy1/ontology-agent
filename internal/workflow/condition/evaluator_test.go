package condition

import (
	"testing"

	agentdsldto "ontofly/internal/agentdsl/dto"
	"ontofly/internal/workflow/variables"
)

func TestEvaluateCaseReadsStructuredSelector(t *testing.T) {
	ctx := variables.NewContext(nil, map[string]any{
		"code": map[string]any{"score": 88.0, "tags": []any{"vip", "active"}},
	})
	matched, results, err := EvaluateCase(ctx, agentdsldto.ConditionCase{
		ID: "qualified", LogicalOperator: "and",
		Conditions: []agentdsldto.Condition{
			{Selector: agentdsldto.Selector{"code", "score"}, Operator: ">=", Value: 80},
			{Selector: agentdsldto.Selector{"code", "tags"}, Operator: "contains", Value: "vip"},
		},
	})
	if err != nil || !matched || len(results) != 2 {
		t.Fatalf("EvaluateCase() = %v, %#v, %v", matched, results, err)
	}
}
