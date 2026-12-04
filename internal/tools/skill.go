package tools

import (
	"context"
	"encoding/json"

	ctxpkg "github.com/cszmzh/qw-claw/internal/context"
	"github.com/cszmzh/qw-claw/internal/schema"
)

// SkillTool 按名称加载当前工作区技能的完整执行指南，系统提示中只有技能目录
type SkillTool struct{}

func NewSkillTool() *SkillTool {
	return &SkillTool{}
}

func (t *SkillTool) Name() string {
	return "skill"
}

func (t *SkillTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name:        t.Name(),
		Description: "加载一个技能的完整执行指南。仅当任务符合系统提示「可用专业技能」中某个技能的触发条件时调用，加载后严格按指南执行。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "技能名称，必须与技能目录中列出的名称完全一致",
				},
			},
			"required": []string{"name"},
		},
	}
}

type skillArgs struct {
	Name string `json:"name"`
}

func (t *SkillTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var input skillArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", newToolError(schema.ErrInvalidArgs, "参数解析失败", err)
	}

	dir, err := workDirFrom(ctx)
	if err != nil {
		return "", err
	}

	body, err := ctxpkg.NewSkillLoader(dir).Load(input.Name)
	if err != nil {
		return "", newToolError(schema.ErrInvalidArgs, "加载技能失败", err)
	}
	return body, nil
}
