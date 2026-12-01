package approval

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cszmzh/qw-claw/internal/schema"
)

// chanPrompter 把收到的审批请求转发到 channel，模拟机器人发出审批消息
type chanPrompter struct {
	reqs chan Request
	err  error
}

func newPrompter() *chanPrompter { return &chanPrompter{reqs: make(chan Request, 1)} }

func (p *chanPrompter) PromptApproval(_ context.Context, req Request) error {
	if p.err != nil {
		return p.err
	}
	p.reqs <- req
	return nil
}

func ctxWith(p Prompter, sessionID string) context.Context {
	return WithPrompter(WithSession(context.Background(), sessionID), p)
}

func bashCall(cmd string) schema.ToolCall {
	args, _ := json.Marshal(map[string]string{"command": cmd})
	return schema.ToolCall{ID: "call_1", Name: "bash", Arguments: args}
}

// waitAsync 在独立协程中等待审批，模拟引擎协程被挂起
func waitAsync(m *Manager, ctx context.Context) <-chan Result {
	out := make(chan Result, 1)
	go func() { out <- m.Wait(ctx, Request{SessionID: SessionFrom(ctx), ToolName: "bash"}) }()
	return out
}

func TestApproveAndReject(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		m := NewManager(time.Second)
		p := newPrompter()
		out := waitAsync(m, ctxWith(p, "s1"))

		req := <-p.reqs
		if len(req.ID) != 6 || req.SessionID != "s1" {
			t.Fatalf("unexpected request: %+v", req)
		}
		if err := m.Resolve("s1", req.ID, allowed, "reason"); err != nil {
			t.Fatal(err)
		}
		if r := <-out; r.Allowed != allowed || r.Reason != "reason" {
			t.Fatalf("result = %+v, want allowed=%v", r, allowed)
		}
		if err := m.Resolve("s1", req.ID, allowed, ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("重复审批应返回 ErrNotFound，got %v", err)
		}
	}
}

func TestResolveFromOtherSessionIsIgnored(t *testing.T) {
	m := NewManager(time.Second)
	p := newPrompter()
	out := waitAsync(m, ctxWith(p, "s1"))

	req := <-p.reqs
	if err := m.Resolve("s2", req.ID, true, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨会话审批应返回 ErrNotFound，got %v", err)
	}
	if err := m.Resolve("s1", req.ID, false, "no"); err != nil {
		t.Fatal(err)
	}
	if r := <-out; r.Allowed {
		t.Fatal("跨会话的批准不应生效")
	}
}

func TestTimeoutRejects(t *testing.T) {
	m := NewManager(20 * time.Millisecond)
	p := newPrompter()
	r := m.Wait(ctxWith(p, "s1"), Request{SessionID: "s1"})
	req := <-p.reqs
	if r.Allowed || r.Reason == "" {
		t.Fatalf("超时应拒绝并给出原因，got %+v", r)
	}
	if err := m.Resolve("s1", req.ID, true, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("超时后的审批应返回 ErrNotFound，got %v", err)
	}
}

func TestCancelRejects(t *testing.T) {
	m := NewManager(time.Minute)
	p := newPrompter()
	ctx, cancel := context.WithCancel(ctxWith(p, "s1"))
	out := waitAsync(m, ctx)
	<-p.reqs
	cancel()
	if r := <-out; r.Allowed {
		t.Fatal("ctx 取消应视为拒绝")
	}
}

func TestNoPrompterOrPromptFailureRejects(t *testing.T) {
	m := NewManager(time.Minute)
	if r := m.Wait(WithSession(context.Background(), "s1"), Request{}); r.Allowed {
		t.Fatal("没有审批渠道时应拒绝")
	}
	p := &chanPrompter{err: errors.New("network")}
	if r := m.Wait(ctxWith(p, "s1"), Request{}); r.Allowed {
		t.Fatal("审批请求发送失败时应拒绝")
	}
	if len(m.pending) != 0 {
		t.Fatalf("pending 未清理: %d", len(m.pending))
	}
}

func TestMiddleware(t *testing.T) {
	m := NewManager(time.Second)
	mw := Middleware(m)

	if ok, _ := mw(context.Background(), bashCall("ls -la")); !ok {
		t.Fatal("普通命令应直接放行")
	}
	if ok, _ := mw(context.Background(), bashCall("rm -rf /")); ok {
		t.Fatal("没有审批渠道时高危命令应被拒绝")
	}

	p := newPrompter()
	type res struct {
		ok     bool
		reason string
	}
	out := make(chan res, 1)
	go func() {
		ok, reason := mw(ctxWith(p, "s1"), bashCall("sudo reboot"))
		out <- res{ok, reason}
	}()
	req := <-p.reqs
	if req.ToolName != "bash" || req.SessionID != "s1" {
		t.Fatalf("unexpected request: %+v", req)
	}
	_ = m.Resolve("s1", req.ID, true, "")
	if r := <-out; !r.ok {
		t.Fatalf("批准后应放行，got %+v", r)
	}
}
