package service

import (
	"fmt"

	"ontofly/internal/agentrun/dto"
)

// todoWriteToolName is the built-in tool that lets the model maintain a task
// checklist during the tool loop.
const todoWriteToolName = "todo_write"

// todoListInstruction teaches the model how to use todo_write when the agent
// node enables the todo list.
const todoListInstruction = "[Todo List 工具]\n" +
	"本节点已启用待办清单能力。开始正式工作前必须先调用内置工具 todo_write 建立完整清单规划步骤；执行过程中每完成或开始一项任务就及时再次调用更新状态。" +
	"每次调用都会全量替换整个清单，status 只能是 pending、in_progress 或 done。"

// todoWriteToolDefinition describes the built-in checklist tool to the model.
func todoWriteToolDefinition() dto.ToolDefinition {
	return dto.ToolDefinition{
		Name: todoWriteToolName,
		Description: "维护任务待办清单，每次调用全量替换整个清单。" +
			"开始工作前先建立清单规划步骤，进行中和完成时及时更新各任务状态。" +
			"status 只能是 pending、in_progress 或 done。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"todos": map[string]any{
					"type":        "array",
					"description": "完整的任务待办清单，全量替换之前的清单",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title":  map[string]any{"type": "string", "description": "任务标题"},
							"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done"}},
						},
						"required": []string{"title", "status"},
					},
				},
			},
			"required": []string{"todos"},
		},
	}
}

// parseTodoWriteArguments validates a todo_write call payload. Invalid input is
// reported back to the model as a tool error instead of failing the run.
func parseTodoWriteArguments(arguments map[string]any) ([]dto.TodoItem, error) {
	raw, ok := arguments["todos"]
	if !ok {
		return nil, fmt.Errorf("todos is required")
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("todos must be an array")
	}
	todos := make([]dto.TodoItem, 0, len(list))
	for index, entry := range list {
		item, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("todos[%d] must be an object", index)
		}
		title, ok := item["title"].(string)
		if !ok || title == "" {
			return nil, fmt.Errorf("todos[%d].title must be a non-empty string", index)
		}
		status, ok := item["status"].(string)
		if !ok {
			return nil, fmt.Errorf("todos[%d].status must be a string", index)
		}
		switch status {
		case "pending", "in_progress", "done":
		default:
			return nil, fmt.Errorf("todos[%d].status %q is invalid, must be one of pending/in_progress/done", index, status)
		}
		todos = append(todos, dto.TodoItem{Title: title, Status: status})
	}
	return todos, nil
}
