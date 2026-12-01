package eval

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
	"github.com/cszmzh/qw-claw/internal/tools"
)

const pricedModel = "hy4-flash"

// writerLLM 收到工具结果前要求写入 answer.txt，之后直接收尾；alwaysCall 时永不收尾
type writerLLM struct{ alwaysCall bool }

func (l writerLLM) Generate(_ context.Context, msgs []schema.Message, _ []schema.ToolDefinition) (*schema.Message, error) {
	usage := &schema.Usage{PromptTokens: 1000, CompletionTokens: 100}
	if last := msgs[len(msgs)-1]; last.ToolCallID != "" && !l.alwaysCall {
		return &schema.Message{Role: schema.RoleAssistant, Content: "完成", Usage: usage}, nil
	}
	return &schema.Message{
		Role:  schema.RoleAssistant,
		Usage: usage,
		ToolCalls: []schema.ToolCall{{
			ID:        "c1",
			Name:      "write_file",
			Arguments: json.RawMessage(`{"path":"answer.txt","content":"42"}`),
		}},
	}, nil
}

func newRunner(t *testing.T, llm provider.LLMProvider) *BenchmarkRunner {
	pool := provider.NewPool(pricedModel, llm)
	pool.Use(func(model string, next provider.LLMProvider) provider.LLMProvider {
		return observability.NewCostTracker(next, model)
	})
	registry := tools.NewRegistry()
	registry.Register(tools.NewWriteFileTool())
	return NewBenchmarkRunner(engine.NewAgentEngine(pool, registry), pricedModel, engine.ModeFast, t.TempDir())
}

func TestRunSuite(t *testing.T) {
	cases := []TestCase{
		{ID: "pass", SetupScript: "echo seed > seed.txt", ValidateScript: "test -f seed.txt && grep -q 42 answer.txt"},
		{ID: "wrong", ValidateScript: "grep -q 43 answer.txt"},
		{ID: "setup_fail", SetupScript: "exit 3", ValidateScript: "true"},
		{ID: "no_validate"},
	}
	results := newRunner(t, writerLLM{}).RunSuite(context.Background(), cases)

	pass := results[0]
	if !pass.Passed || pass.ErrorMsg != "" {
		t.Fatalf("pass 用例应通过: %+v", pass)
	}
	if pass.PromptTokens != 2000 || pass.CompletionTokens != 200 || pass.TotalCostCNY <= 0 {
		t.Fatalf("账单应来自 CostTracker 的两次调用: %+v", pass)
	}
	if !strings.Contains(pass.WorkDir, "pass_") {
		t.Fatalf("工作区应以用例 ID 为前缀: %s", pass.WorkDir)
	}

	if r := results[1]; r.Passed || !strings.Contains(r.ErrorMsg, "验证脚本未通过") {
		t.Fatalf("wrong 用例应判卷失败: %+v", r)
	}
	if r := results[2]; r.Passed || !strings.Contains(r.ErrorMsg, "Setup 失败") || r.PromptTokens != 0 {
		t.Fatalf("setup_fail 用例不应启动 Agent: %+v", r)
	}
	if r := results[3]; r.Passed || !strings.Contains(r.ErrorMsg, "ValidateScript") {
		t.Fatalf("缺少校验脚本的用例不能判为通过: %+v", r)
	}
}

func TestRunSuiteMaxTurns(t *testing.T) {
	cases := []TestCase{{ID: "loop", ValidateScript: "true", MaxTurns: 2}}
	r := newRunner(t, writerLLM{alwaysCall: true}).RunSuite(context.Background(), cases)[0]
	if r.Passed || !strings.Contains(r.ErrorMsg, "最大轮数 2") {
		t.Fatalf("超过轮数上限应判为失败: %+v", r)
	}
	if r.PromptTokens != 2000 {
		t.Fatalf("失败用例也应记录已产生的消耗: %+v", r)
	}
}

func TestRunSuiteEmpty(t *testing.T) {
	if got := newRunner(t, writerLLM{}).RunSuite(context.Background(), nil); len(got) != 0 {
		t.Fatalf("空评测集应返回空结果, got %v", got)
	}
}
