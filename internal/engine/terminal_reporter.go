package engine

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/cszmzh/qw-claw/internal/observability"
)

const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiCyan   = "\033[36m"
)

// TerminalReporter 实现了 Reporter 接口，用于在终端直观地打印 Agent 的状态。
// 并发工具会同时回调，每个事件拼成一整段后在锁内一次性输出，避免多行内容交错
type TerminalReporter struct {
	mu    sync.Mutex
	color bool
}

// NewTerminalReporter 设置了 NO_COLOR 或 stdout 不是终端（如重定向到文件）时关闭颜色
func NewTerminalReporter() *TerminalReporter {
	return &TerminalReporter{color: colorEnabled()}
}

func colorEnabled() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	fi, err := os.Stdout.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func (r *TerminalReporter) paint(code, s string) string {
	if !r.color {
		return s
	}
	return code + s + ansiReset
}

func (r *TerminalReporter) print(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Print(s)
}

func (r *TerminalReporter) OnThinking(ctx context.Context) {
	r.print("\n" + r.paint(ansiYellow, "[🤔 思考中] 模型正在推理...") + "\n")
}

func (r *TerminalReporter) OnToolCall(ctx context.Context, toolName string, args string) {
	// 截断过长的参数显示，保持终端清爽
	displayArgs := strings.ReplaceAll(args, "\n", "\\n")
	displayArgs = strings.ReplaceAll(displayArgs, "\r", "\\r")
	displayArgs = observability.Truncate(displayArgs, 150)
	r.print(r.paint(ansiCyan, "[🛠️ 调用工具] "+toolName) + "\n   参数: " + displayArgs + "\n")
}

func (r *TerminalReporter) OnToolResult(ctx context.Context, toolName string, result string, isError bool) {
	if !isError {
		r.print(r.paint(ansiGreen, "[✅ 执行成功] "+toolName) + "\n")
		return
	}
	out := r.paint(ansiRed, "[❌ 执行失败] "+toolName) + "\n"
	if result != "" {
		out += "   错误: " + result + "\n"
	}
	r.print(out)
}

func (r *TerminalReporter) OnMessage(ctx context.Context, content string) {
	if content == "" {
		return
	}
	r.print("\n" + r.paint(ansiBold, "🤖 Agent 回复:") + "\n" + content + "\n\n")
}
