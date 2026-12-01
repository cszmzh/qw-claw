package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/schema"
)

type fakeRunner struct {
	gotPrompt string
	summary   string
	err       error
}

func (r *fakeRunner) RunSub(_ context.Context, taskPrompt string, _ Registry) (string, error) {
	r.gotPrompt = taskPrompt
	return r.summary, r.err
}

func TestSubagentToolExecute(t *testing.T) {
	ctx := context.Background()

	t.Run("空指令", func(t *testing.T) {
		tool := NewSubagentTool(&fakeRunner{}, NewRegistry())
		_, err := tool.Execute(ctx, json.RawMessage(`{"task_prompt":"  "}`))
		if CodeOf(err) != schema.ErrInvalidArgs {
			t.Fatalf("空 task_prompt 应返回 ErrInvalidArgs, got %v", err)
		}
	})

	t.Run("成功汇报", func(t *testing.T) {
		runner := &fakeRunner{summary: "密码是 42"}
		tool := NewSubagentTool(runner, NewRegistry())
		out, err := tool.Execute(ctx, json.RawMessage(`{"task_prompt":"找密码"}`))
		if err != nil {
			t.Fatal(err)
		}
		if runner.gotPrompt != "找密码" || !strings.HasPrefix(out, "【子智能体探索报告】") || !strings.Contains(out, "密码是 42") {
			t.Fatalf("汇报不符合预期: prompt=%q out=%q", runner.gotPrompt, out)
		}
	})

	t.Run("子循环失败", func(t *testing.T) {
		tool := NewSubagentTool(&fakeRunner{err: errors.New("超过轮次")}, NewRegistry())
		_, err := tool.Execute(ctx, json.RawMessage(`{"task_prompt":"找密码"}`))
		if CodeOf(err) != schema.ErrSubagentFailed {
			t.Fatalf("子循环失败应返回 ErrSubagentFailed, got %v", err)
		}
	})
}
