package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/schema"
)

type countingTool struct{ calls int }

func (t *countingTool) Name() string { return "count" }
func (t *countingTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{Name: t.Name()}
}
func (t *countingTool) Execute(context.Context, json.RawMessage) (string, error) {
	t.calls++
	return "ok", nil
}

func TestMiddlewareChain(t *testing.T) {
	tool := &countingTool{}
	r := NewRegistry()
	r.Register(tool)

	var order []string
	r.Use(func(context.Context, schema.ToolCall) (bool, string) {
		order = append(order, "first")
		return true, ""
	})
	allow := true
	r.Use(func(context.Context, schema.ToolCall) (bool, string) {
		order = append(order, "second")
		return allow, "人工拒绝"
	})

	call := schema.ToolCall{ID: "c1", Name: "count"}
	if res := r.Execute(context.Background(), call); res.IsError || tool.calls != 1 {
		t.Fatalf("全部放行时应执行工具，got %+v", res)
	}
	if strings.Join(order, ",") != "first,second" {
		t.Fatalf("middleware 执行顺序 = %v", order)
	}

	allow = false
	res := r.Execute(context.Background(), call)
	if !res.IsError || res.ErrorCode != schema.ErrApprovalRejected || !strings.Contains(res.Output, "人工拒绝") {
		t.Fatalf("拦截结果不符合预期: %+v", res)
	}
	if tool.calls != 1 {
		t.Fatal("被拦截时不应执行工具")
	}
}

func TestExecuteRecordsToolSpan(t *testing.T) {
	r := NewRegistry()
	r.Register(&countingTool{})
	allow := true
	r.Use(func(context.Context, schema.ToolCall) (bool, string) { return allow, "人工拒绝" })

	ctx, root := observability.StartSpan(context.Background(), "Turn-1")
	r.Execute(ctx, schema.ToolCall{ID: "c1", Name: "count", Arguments: json.RawMessage(`{"a":1}`)})
	allow = false
	r.Execute(ctx, schema.ToolCall{ID: "c2", Name: "count"})

	if len(root.Children) != 2 {
		t.Fatalf("children = %d, want 2", len(root.Children))
	}
	ok, rejected := root.Children[0], root.Children[1]
	if ok.Name != "Tool.Execute" || ok.Attributes["tool_name"] != "count" || ok.Attributes["arguments"] != `{"a":1}` ||
		ok.Attributes["output_preview"] != "ok" || ok.Attributes["output_len"] != 2 || ok.EndTime.IsZero() {
		t.Fatalf("成功调用的 Span 不符合预期: %+v", ok)
	}
	if rejected.Attributes["intercepted"] != true || rejected.Attributes["reject_reason"] != "人工拒绝" ||
		rejected.Attributes["error_code"] != schema.ErrApprovalRejected {
		t.Fatalf("拦截调用的 Span 不符合预期: %+v", rejected.Attributes)
	}
}
