package tools

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/cszmzh/qw-claw/internal/schema"
)

// AgentRunner 引擎向工具暴露的子循环执行能力；定义在 tools 包中以避免 tools -> engine 的循环依赖
type AgentRunner interface {
	// RunSub 以纯净上下文跑完一次受限的 ReAct 子循环，返回子智能体的最终汇报
	RunSub(ctx context.Context, taskPrompt string, registry Registry) (string, error)
}

// SubagentTool 派出子智能体独立完成一个问题，主上下文只接收它的汇报。
// registry 不应包含 spawn_subagent 本身，防止子智能体递归派生
type SubagentTool struct {
	runner   AgentRunner
	registry Registry
}

func NewSubagentTool(runner AgentRunner, registry Registry) *SubagentTool {
	return &SubagentTool{runner: runner, registry: registry}
}

func (t *SubagentTool) Name() string {
	return "spawn_subagent"
}

func (t *SubagentTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name: t.Name(),
		Description: "派出一个子智能体独立完成一个问题：排查、修复、验证，最后返回汇报（根因、改动、验证结果、未解决的问题）。" +
			"有多个互不相关的问题时，在同一条回复里为每个问题各调用一次本工具，它们会同时执行，每份汇报单独返回。" +
			"同一个文件、同一个服务或同一批进程不要交给两个子智能体，否则会互相覆盖。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"task_prompt": map[string]interface{}{
					"type":        "string",
					"description": "交给子智能体的任务：写清要解决的问题、允许操作的范围（涉及哪些文件、服务或进程）和完成标准。",
				},
			},
			"required": []string{"task_prompt"},
		},
	}
}

type subagentArgs struct {
	TaskPrompt string `json:"task_prompt"`
}

func (t *SubagentTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var input subagentArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", newToolError(schema.ErrInvalidArgs, "参数解析失败", err)
	}
	if strings.TrimSpace(input.TaskPrompt) == "" {
		return "", newToolError(schema.ErrInvalidArgs, "参数校验失败", errors.New("task_prompt 不能为空"))
	}

	log.Printf("[Subagent] 主 Agent 发起委派，正在拉起子智能体: %s\n", input.TaskPrompt)

	// 只阻塞本次调用；同一回复里的多次调用由主循环的工具批次并发执行，不设上限。
	// ctx 中的工作区、审批会话与 Reporter 原样透传给子循环
	summary, err := t.runner.RunSub(ctx, input.TaskPrompt, t.registry)
	if err != nil {
		return "", newToolError(schema.ErrSubagentFailed, "子智能体执行失败", err)
	}

	log.Println("[Subagent] 子智能体任务结束，汇报返回主干")
	return "【子智能体汇报】:\n" + summary, nil
}
