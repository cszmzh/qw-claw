package engine

import (
	"context"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
	"github.com/cszmzh/qw-claw/internal/tools"
	"log"
)

// 发动机
type AgentEngine struct {
	Provider provider.LLMProvider
	Registry tools.Registry
	// 工作区，作为 Agent 的边界
	Workdir string
	// 新增慢思考模式
	EnableThinking bool
}

func NewAgentEngine(p provider.LLMProvider, r tools.Registry, workDir string, enableThinking bool) *AgentEngine {
	return &AgentEngine{
		Provider:       p,
		Registry:       r,
		Workdir:        workDir,
		EnableThinking: enableThinking,
	}
}

// 启动 Agent 生命周期
func (e *AgentEngine) Run(ctx context.Context, userPrompt string) error {
	log.Printf("[Engine] Agent 启动，工作区：%s\n", e.Workdir)
	log.Printf("[Engine] 慢思考模式开关：%v\n", e.EnableThinking)

	// 1. 初始化会话 Context（上下文）
	contextHistory := []schema.Message{
		{
			Role:    schema.RoleSystem,
			Content: "You are qw-claw, an expert coding assistant. You have full access to tools in the workspace.",
		},
		{
			Role:    schema.RoleUser,
			Content: userPrompt,
		},
	}

	turnCount := 0

	// 2. 循环
	for {
		turnCount += 1
		log.Printf("====== [Turn %d] ======\n", turnCount)

		// ====== 第一阶段：慢思考，取消工具进行强制思考 ======
		if e.EnableThinking {
			log.Printf("[Engine][Phase 1] 正在进行慢思考......")

			thinkResponse, err := e.Provider.Generate(ctx, contextHistory, nil)
			if err != nil {
				return fmt.Errorf("慢思考失败，请检查模型调用：%w", err)
			}

			// 追加思考结果到上下文
			if thinkResponse.Content != "" {
				fmt.Printf("[思考结果] %s\n", thinkResponse.Content)
				contextHistory = append(contextHistory, *thinkResponse)
			}
		}

		// ====== 第二阶段，带工具的请求 ======
		// 发起模型请求（Reasoning）
		log.Printf("[Engine][Phase 2] 正在思考 Reasoning......")

		// 获取工具定义
		availableTools := e.Registry.GetAvailableTools()

		responseMsg, err := e.Provider.Generate(ctx, contextHistory, availableTools)
		if err != nil {
			return fmt.Errorf("模型请求失败：%w", err)
		}

		// 响应追加到上下文
		contextHistory = append(contextHistory, *responseMsg)

		// 打印模型回复
		if responseMsg.Content != "" {
			fmt.Printf("模型回复：%s\n", responseMsg.Content)
		}

		// 3. 结束循环判断，如果没有工具调用则跳出
		if len(responseMsg.ToolCalls) == 0 {
			log.Println("[Engine] 已完成任务，退出循环")
			break
		}

		// 4. 行动（Action）与观察（Observation）
		log.Printf("[Engine] 模型请求调用 %d 个工具...", len(responseMsg.ToolCalls))

		for _, toolCall := range responseMsg.ToolCalls {
			log.Printf("  * 执行工具 [%s]，参数[%s]\n", toolCall.Name, string(toolCall.Arguments))

			// 执行工具
			result := e.Registry.Execute(ctx, toolCall)

			if result.IsError {
				log.Printf("  * 工具执行出错：%s\n", result.Output)
			} else {
				// 这里有个坑，Go 中对 string 进行 len 返回的是字节数，与 Python 不同
				log.Printf("  * 工具执行成功，返回字节数：%d", len(result.Output))
			}

			// 将工具执行的结果追加到上下文
			observationMsg := schema.Message{
				Role:       schema.RoleUser,
				Content:    result.Output,
				ToolCallID: toolCall.ID,
			}
			contextHistory = append(contextHistory, observationMsg)
		}
	}
	return nil
}
