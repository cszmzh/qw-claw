package observability

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cszmzh/qw-claw/internal/schema"
)

func TestSpanNesting(t *testing.T) {
	ctx, root := StartSpan(context.Background(), "root")
	childCtx, child := StartSpan(ctx, "child")
	_, grandchild := StartSpan(childCtx, "grandchild")
	time.Sleep(5 * time.Millisecond)
	grandchild.End()
	child.End()
	root.End()

	if SpanFromContext(ctx) != root || SpanFromContext(childCtx) != child {
		t.Fatal("ctx 中应携带最新创建的 Span")
	}
	if len(root.Children) != 1 || root.Children[0] != child || len(child.Children) != 1 || child.Children[0] != grandchild {
		t.Fatalf("父子关系错误: %+v", root)
	}
	if root.DurationMs < 5 || root.EndTime.Before(child.EndTime) {
		t.Fatalf("耗时异常: root=%dms", root.DurationMs)
	}
}

func TestSpanConcurrentChildren(t *testing.T) {
	ctx, root := StartSpan(context.Background(), "turn")
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			_, span := StartSpan(ctx, "tool")
			span.SetAttr("k", "v")
			root.SetAttr("last", "x")
			span.End()
		})
	}
	wg.Wait()
	root.End()
	if len(root.Children) != 50 {
		t.Fatalf("children = %d, want 50", len(root.Children))
	}
}

func TestNilSpanIsSafe(t *testing.T) {
	span := SpanFromContext(context.Background())
	if span != nil {
		t.Fatal("没有 Span 时应返回 nil")
	}
	span.SetAttr("k", "v")
	span.SetError(errors.New("boom"))
	span.End()
}

func TestTruncateKeepsValidUTF8(t *testing.T) {
	if got := Truncate("短文本", 10); got != "短文本" {
		t.Fatalf("got %q", got)
	}
	got := Truncate("你好世界abc", 3)
	if got != "你好世..." || !utf8.ValidString(got) {
		t.Fatalf("got %q", got)
	}
}

func TestExportToFile(t *testing.T) {
	ctx, root := StartSpan(context.Background(), "Agent.Run")
	_, child := StartSpan(ctx, "Turn-1")
	child.SetAttr("context_message_count", 3)
	child.End()
	root.End()

	dir := t.TempDir()
	path, err := ExportToFile(root, dir, "chat/a:b")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != filepath.Join(dir, ".claw", "traces") || !strings.HasPrefix(filepath.Base(path), "trace_chat_a_b_") {
		t.Fatalf("path = %s", path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Span
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "Agent.Run" || len(got.Children) != 1 || got.Children[0].Attributes["context_message_count"] != float64(3) {
		t.Fatalf("导出内容不符合预期: %s", data)
	}
}

func TestCostTrackerEnrichesCurrentSpan(t *testing.T) {
	withPrice(t, "m", 2, 8)
	next := fakeProvider{msg: &schema.Message{Usage: &schema.Usage{PromptTokens: 1000, CompletionTokens: 500}}}
	ctx, span := StartSpan(context.Background(), "LLM.Action")
	if _, err := NewCostTracker(next, "m").Generate(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	if span.Attributes["model"] != "m" || span.Attributes["prompt_tokens"] != 1000 || span.Attributes["completion_tokens"] != 500 {
		t.Fatalf("attributes = %+v", span.Attributes)
	}

	ctx, span = StartSpan(context.Background(), "LLM.Action")
	_, _ = NewCostTracker(fakeProvider{err: errors.New("boom")}, "m").Generate(ctx, nil, nil)
	if span.Attributes["error"] != "boom" {
		t.Fatalf("失败调用应记录 error: %+v", span.Attributes)
	}
}
