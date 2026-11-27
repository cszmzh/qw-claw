package engine

import (
	"context"
	"fmt"
)

// TerminalReporter 将引擎输出直接打印到终端 stdout
type TerminalReporter struct{}

func (r *TerminalReporter) OnThinking(ctx context.Context) {
	fmt.Println("🤔 模型正在慢思考 (Thinking)...")
}

func (r *TerminalReporter) OnToolCall(ctx context.Context, toolName string, args string) {
	fmt.Printf("🛠️  调用工具: %s\n参数: %s\n", toolName, args)
}

func (r *TerminalReporter) OnToolResult(ctx context.Context, toolName string, result string, isError bool) {
	if isError {
		fmt.Printf("⚠️  工具出错 (%s): %s\n", toolName, result)
	} else {
		fmt.Printf("✅ 工具执行成功 (%s): %s\n", toolName, result)
	}
}

func (r *TerminalReporter) OnMessage(ctx context.Context, content string) {
	fmt.Println(content)
}

// 编译时类型检查：确保 TerminalReporter 实现了 Reporter 接口
var _ Reporter = (*TerminalReporter)(nil)
