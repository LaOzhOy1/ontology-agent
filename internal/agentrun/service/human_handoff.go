package service

import (
	"fmt"
	"strings"

	"ontofly/internal/agentrun/dto"
)

const humanHandoffToolName = "human_handoff"

const humanHandoffInstruction = "[Human Handoff 工具]\n" +
	"本节点已启用人工介入。需要用户审批、选择或补充信息时，调用 human_handoff 暂停执行。" +
	"prompt 必须明确说明准备执行的动作和需要用户确认的内容。"

func humanHandoffToolDefinition() dto.ToolDefinition {
	return dto.ToolDefinition{
		Name:        humanHandoffToolName,
		Description: "暂停当前 Agent 执行并请求用户确认、选择或补充信息。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"prompt": map[string]any{
					"type":        "string",
					"description": "展示给用户的确认问题，必须包含待执行动作的简要说明",
				},
			},
			"required": []string{"prompt"},
		},
	}
}

func parseHumanHandoffPrompt(arguments map[string]any) (string, error) {
	prompt, _ := arguments["prompt"].(string)
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return "", fmt.Errorf("prompt is required")
	}
	return prompt, nil
}
