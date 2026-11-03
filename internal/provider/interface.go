package provider

import (
	"context"
	"github.com/cszmzh/qw-claw/internal/schema"
)

type LLMProvider interface {
	// 接收当前的上下文历史，可用工具列表，并发起一次模型推理
	Generate(ctx context.Context, messages []schema.Message, availableTools []schema.ToolDefinition) (*schema.Message, error)
}
