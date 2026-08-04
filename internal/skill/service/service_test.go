package service

import (
	"context"
	"strings"
	"testing"

	"ontofly/internal/skill/dto"
)

func TestDispatchRunsBoundCurrentTimeSkill(t *testing.T) {
	service := NewDefault()

	response, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"current_time"},
		Name:            "current_time",
		Arguments:       map[string]any{},
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if response.Content == "" {
		t.Fatal("current_time content is empty")
	}
}

func TestIDsReturnsStableSortedCatalog(t *testing.T) {
	service := NewDefault()
	ids := service.IDs()
	want := []string{"current_time", "human_handoff", "simple_calculator"}
	if len(ids) != len(want) {
		t.Fatalf("IDs = %#v, want %#v", ids, want)
	}
	for index := range want {
		if ids[index] != want[index] {
			t.Fatalf("IDs = %#v, want %#v", ids, want)
		}
	}
}

func TestDispatchRejectsUnboundSkill(t *testing.T) {
	service := NewDefault()

	_, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"current_time"},
		Name:            "simple_calculator",
		Arguments: map[string]any{
			"expression": "1+1",
		},
	})
	if err == nil {
		t.Fatal("Dispatch returned nil error")
	}
	if !strings.Contains(err.Error(), "not bound") {
		t.Fatalf("error = %q, want not bound", err.Error())
	}
}

func TestDispatchRunsSimpleCalculatorSkill(t *testing.T) {
	service := NewDefault()

	response, err := service.Dispatch(context.Background(), dto.DispatchRequest{
		AllowedSkillIDs: []string{"simple_calculator"},
		Name:            "simple_calculator",
		Arguments: map[string]any{
			"expression": "2*3",
		},
	})
	if err != nil {
		t.Fatalf("Dispatch returned error: %v", err)
	}
	if !strings.Contains(response.Content, `"value":6`) {
		t.Fatalf("content = %q, want value 6", response.Content)
	}
}
