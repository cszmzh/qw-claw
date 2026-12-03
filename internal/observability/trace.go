package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type traceKey struct{}

// Span 链路追踪中的一个操作节点，子 Span 构成一棵树，最终整棵导出为 JSON。
// 所有方法允许 nil 接收者，未开启追踪的调用路径无需判空
type Span struct {
	Name       string         `json:"name"`
	StartTime  time.Time      `json:"start_time"`
	EndTime    time.Time      `json:"end_time"`
	DurationMs int64          `json:"duration_ms"`
	Attributes map[string]any `json:"attributes,omitempty"`
	Children   []*Span        `json:"children,omitempty"`

	// 并发工具会同时向同一个父 Span 挂载子节点、写入属性
	mu sync.Mutex
}

// StartSpan 创建 Span 并挂到 ctx 中的父 Span 下，返回携带新 Span 的衍生 ctx
func StartSpan(ctx context.Context, name string) (context.Context, *Span) {
	span := &Span{Name: name, StartTime: time.Now(), Attributes: make(map[string]any)}
	if parent := SpanFromContext(ctx); parent != nil {
		parent.mu.Lock()
		parent.Children = append(parent.Children, span)
		parent.mu.Unlock()
	}
	return context.WithValue(ctx, traceKey{}, span), span
}

// SpanFromContext 取出 ctx 中当前的 Span，不存在时返回 nil
func SpanFromContext(ctx context.Context) *Span {
	span, _ := ctx.Value(traceKey{}).(*Span)
	return span
}

func (s *Span) End() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.EndTime = time.Now()
	s.DurationMs = s.EndTime.Sub(s.StartTime).Milliseconds()
}

func (s *Span) SetAttr(key string, value any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Attributes[key] = value
}

func (s *Span) SetError(err error) {
	if err != nil {
		s.SetAttr("error", err.Error())
	}
}

// MaxConversationRunes 写入 Trace 的用户输入与模型回复上限（按字符）。
// 工具输出仍用更短的预览，避免把命令回显整段塞进链路文件。
const MaxConversationRunes = 8000

// Truncate 按字符截断，避免把中文切成非法 UTF-8 写进 Trace
func Truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

// ExportToFile 将已结束的根 Span 写入 <workDir>/.claw/traces，返回文件路径。
// 调用时整棵树不能再有并发写入
func ExportToFile(root *Span, workDir, sessionID string) (string, error) {
	traceDir := filepath.Join(workDir, ".claw", "traces")
	if err := os.MkdirAll(traceDir, 0o755); err != nil {
		return "", err
	}
	safeID := strings.Map(func(r rune) rune {
		if r == '-' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, sessionID)
	// UnixNano 避免同一会话短时间内多次运行导致文件名碰撞
	path := filepath.Join(traceDir, fmt.Sprintf("trace_%s_%d.json", safeID, time.Now().UnixNano()))

	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0o644)
}
