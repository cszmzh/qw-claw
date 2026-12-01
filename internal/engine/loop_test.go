package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
)

func newRunSession(t *testing.T) *Session {
	s := NewSession("test", t.TempDir())
	s.UpdateSettings(func(st *Settings) { *st = Settings{Model: "fake", Mode: ModeFast} })
	return s
}

func TestRunMaxTurns(t *testing.T) {
	llm := &scriptedLLM{responses: []schema.Message{toolCallMsg("c1")}}
	eng := NewAgentEngine(provider.NewPool("fake", llm), newSubRegistry())

	err := eng.Run(WithMaxTurns(context.Background(), 3), newRunSession(t), "一直调用工具", nil)
	if err == nil || !strings.Contains(err.Error(), "最大轮数 3") {
		t.Fatalf("超过轮数上限应返回错误, got %v", err)
	}
	if len(llm.requests) != 3 {
		t.Fatalf("模型调用次数 = %d, want 3", len(llm.requests))
	}
}

func TestRunWithinMaxTurns(t *testing.T) {
	llm := &scriptedLLM{responses: []schema.Message{
		toolCallMsg("c1"),
		{Role: schema.RoleAssistant, Content: "完成"},
	}}
	eng := NewAgentEngine(provider.NewPool("fake", llm), newSubRegistry())

	if err := eng.Run(WithMaxTurns(context.Background(), 2), newRunSession(t), "调用一次工具", nil); err != nil {
		t.Fatalf("恰好在上限内完成不应报错: %v", err)
	}
}
