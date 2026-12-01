package engine

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
	"github.com/cszmzh/qw-claw/internal/tools"
)

// scriptedLLM 依次返回预设的响应，最后一条重复使用，并记录每次收到的上下文
type scriptedLLM struct {
	responses []schema.Message
	requests  [][]schema.Message
}

func (l *scriptedLLM) Generate(_ context.Context, msgs []schema.Message, _ []schema.ToolDefinition) (*schema.Message, error) {
	l.requests = append(l.requests, append([]schema.Message(nil), msgs...))
	idx := len(l.requests) - 1
	if idx >= len(l.responses) {
		idx = len(l.responses) - 1
	}
	resp := l.responses[idx]
	return &resp, nil
}

type echoTool struct{}

func (echoTool) Name() string { return "echo" }
func (echoTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{Name: "echo"}
}
func (echoTool) Execute(context.Context, json.RawMessage) (string, error) { return "found", nil }

type recordingReporter struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordingReporter) OnThinking(context.Context) {}
func (r *recordingReporter) OnToolCall(_ context.Context, name string, _ string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
}
func (r *recordingReporter) OnToolResult(context.Context, string, string, bool) {}
func (r *recordingReporter) OnMessage(context.Context, string)                  {}

func subCtx(llm provider.LLMProvider, reporter Reporter) context.Context {
	ctx := tools.WithWorkDir(context.Background(), "/tmp/ws")
	ctx = context.WithValue(ctx, llmKey{}, llm)
	return context.WithValue(ctx, reporterKey{}, reporter)
}

func newSubRegistry() tools.Registry {
	r := tools.NewRegistry()
	r.Register(echoTool{})
	return r
}

func toolCallMsg(id string) schema.Message {
	return schema.Message{
		Role:      schema.RoleAssistant,
		ToolCalls: []schema.ToolCall{{ID: id, Name: "echo", Arguments: json.RawMessage(`{}`)}},
	}
}

func TestRunSubReturnsReport(t *testing.T) {
	llm := &scriptedLLM{responses: []schema.Message{
		toolCallMsg("c1"),
		{Role: schema.RoleAssistant, Content: "密码是 42"},
	}}
	reporter := &recordingReporter{}
	eng := NewAgentEngine(&provider.Pool{}, tools.NewRegistry())

	got, err := eng.RunSub(subCtx(llm, reporter), "找密码", newSubRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if got != "密码是 42" {
		t.Fatalf("汇报 = %q", got)
	}

	// 首轮请求只能有子智能体自己的 system prompt 与任务指令，不带主干历史
	first := llm.requests[0]
	if len(first) != 2 || first[0].Role != schema.RoleSystem || first[1].Content != "找密码" {
		t.Fatalf("子智能体上下文不纯净: %+v", first)
	}
	if !strings.Contains(first[0].Content, "/tmp/ws") {
		t.Fatal("system prompt 应包含当前工作区")
	}
	// 第二轮应带上工具调用与观察结果
	if last := llm.requests[1]; last[len(last)-1].ToolCallID != "c1" || last[len(last)-1].Content != "found" {
		t.Fatalf("第二轮缺少工具观察结果: %+v", last)
	}
	if len(reporter.calls) != 1 || reporter.calls[0] != "[Subagent] echo" {
		t.Fatalf("Reporter 应收到带前缀的工具调用, got %v", reporter.calls)
	}
}

func TestRunSubTurnLimit(t *testing.T) {
	llm := &scriptedLLM{responses: []schema.Message{toolCallMsg("c1")}}
	eng := NewAgentEngine(&provider.Pool{}, tools.NewRegistry())

	_, err := eng.RunSub(subCtx(llm, nil), "找密码", newSubRegistry())
	if err == nil || !strings.Contains(err.Error(), "强制召回") {
		t.Fatalf("超过轮次上限应返回错误, got %v", err)
	}
	if len(llm.requests) != maxSubTurns {
		t.Fatalf("模型调用次数 = %d, want %d", len(llm.requests), maxSubTurns)
	}
}
