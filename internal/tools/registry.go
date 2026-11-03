package tools

import (
	"context"
	"github.com/cszmzh/qw-claw/internal/schema"
)

type Registry interface {
	// 返回当前所有可用的工具 Schema
	GetAvailableTools() []schema.ToolDefinition

	// 执行工具并返回结果
	Execute(ctx context.Context, call schema.ToolCall) schema.ToolResult
}
