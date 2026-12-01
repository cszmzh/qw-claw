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

// SubagentTool 派出子智能体执行探索任务，主上下文只接收它的精炼汇报。
// registry 不应包含 spawn_subagent 本身和写入类工具，防止子智能体递归派生或改动工作区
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
		Name:        t.Name(),
		Description: "派出一个专门用于深度探索（Exploration）的子智能体。当你需要阅读大量代码、跨文件查找逻辑时请调用此工具。它在探索完毕后，会给你返回一份极度精炼的摘要报告。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"task_prompt": map[string]interface{}{
					"type":        "string",
					"description": "给子智能体下达的明确探索指令。",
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

	// 阻塞等待子循环跑完；ctx 中的工作区、审批会话与 Reporter 原样透传给子循环
	summary, err := t.runner.RunSub(ctx, input.TaskPrompt, t.registry)
	if err != nil {
		return "", newToolError(schema.ErrSubagentFailed, "子智能体执行失败", err)
	}

	log.Println("[Subagent] 子智能体任务结束，汇报返回主干")
	return "【子智能体探索报告】:\n" + summary, nil
}
