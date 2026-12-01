package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/schema"
)

func newCall(name, args string) schema.ToolCall {
	return schema.ToolCall{ID: "id", Name: name, Arguments: json.RawMessage(args)}
}

func failResult() schema.ToolResult { return schema.ToolResult{IsError: true} }
func okResult() schema.ToolResult   { return schema.ToolResult{} }

func TestReminderTriggersAtThresholdThenResets(t *testing.T) {
	r := NewReminderInjector()
	c := newCall("read_file", `{"path":"a.go"}`)

	for i := 1; i <= 6; i++ {
		msg := r.CheckAndInject([]schema.ToolCall{c}, []schema.ToolResult{failResult()})
		shouldTrigger := i%3 == 0
		if (msg != nil) != shouldTrigger {
			t.Fatalf("第 %d 次失败：期望触发=%v，实际消息=%v", i, shouldTrigger, msg)
		}
		if msg != nil {
			if msg.Role != schema.RoleUser || msg.ToolCallID != "" {
				t.Fatalf("提醒应为不带 ToolCallID 的 user 消息: %+v", msg)
			}
			if !strings.Contains(msg.Content, "[SYSTEM REMINDER") || !strings.Contains(msg.Content, "read_file") {
				t.Fatalf("提醒内容不符合预期: %q", msg.Content)
			}
		}
	}
}

func TestReminderSuccessResetsCount(t *testing.T) {
	r := NewReminderInjector()
	c := newCall("bash", `{"command":"make"}`)

	r.CheckAndInject([]schema.ToolCall{c}, []schema.ToolResult{failResult()})
	r.CheckAndInject([]schema.ToolCall{c}, []schema.ToolResult{failResult()})
	r.CheckAndInject([]schema.ToolCall{c}, []schema.ToolResult{okResult()})

	for i := 0; i < 2; i++ {
		if msg := r.CheckAndInject([]schema.ToolCall{c}, []schema.ToolResult{failResult()}); msg != nil {
			t.Fatalf("成功后计数应重置，第 %d 次失败不应触发", i+1)
		}
	}
	if msg := r.CheckAndInject([]schema.ToolCall{c}, []schema.ToolResult{failResult()}); msg == nil {
		t.Fatal("重置后第 3 次连续失败应触发")
	}
}

func TestReminderDifferentArgsDoNotAccumulate(t *testing.T) {
	r := NewReminderInjector()
	for _, args := range []string{`{"path":"a"}`, `{"path":"b"}`, `{"path":"c"}`} {
		if msg := r.CheckAndInject([]schema.ToolCall{newCall("read_file", args)}, []schema.ToolResult{failResult()}); msg != nil {
			t.Fatalf("不同参数不应累计: %s", args)
		}
	}
}

func TestReminderCanonicalizesJSONArgs(t *testing.T) {
	r := NewReminderInjector()
	variants := []string{
		`{"path":"a","offset":1}`,
		`{ "offset": 1, "path": "a" }`,
		`{"offset":1,"path":"a"}`,
	}
	var msg *schema.Message
	for _, args := range variants {
		msg = r.CheckAndInject([]schema.ToolCall{newCall("read_file", args)}, []schema.ToolResult{failResult()})
	}
	if msg == nil {
		t.Fatal("键顺序或空白不同的相同参数应视为同一指纹")
	}
}

func TestReminderParallelSuccessDoesNotMaskFailure(t *testing.T) {
	r := NewReminderInjector()
	calls := []schema.ToolCall{
		newCall("read_file", `{"path":"ok.go"}`),
		newCall("edit_file", `{"path":"x.go","old":"foo","new":"bar"}`),
	}
	results := []schema.ToolResult{okResult(), failResult()}

	var msg *schema.Message
	for i := 0; i < 3; i++ {
		msg = r.CheckAndInject(calls, results)
	}
	if msg == nil || !strings.Contains(msg.Content, "edit_file") {
		t.Fatalf("同轮其他工具成功不应掩盖失败工具的死循环: %v", msg)
	}
	if strings.Contains(msg.Content, "read_file") {
		t.Fatalf("成功的工具不应出现在提醒中: %q", msg.Content)
	}
}
