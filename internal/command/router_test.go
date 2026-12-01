package command

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
)

const sid = "test:chat"

func newTestRouter(t *testing.T) (*Router, *engine.SessionManager) {
	return newTestRouterWith(t, approval.NewManager(time.Minute))
}

func newTestRouterWith(t *testing.T, approvals *approval.Manager) (*Router, *engine.SessionManager) {
	t.Setenv("API_KEY", "test")
	t.Setenv("LLM_BASE_URL", "http://localhost")
	t.Setenv("LLM_MESSAGE_FORMAT", "openai")
	t.Setenv("LLM_MODEL", "m1")
	t.Setenv("LLM_MODELS", "m2, m1 ,m3")

	pool, err := provider.NewPoolFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(pool.Models(), ","); got != "m1,m2,m3" {
		t.Fatalf("models = %s", got)
	}

	sessions := engine.NewSessionManager()
	sessions.SetDefaults(engine.Settings{Model: pool.Default(), Mode: engine.ModeThink})
	return NewRouter(sessions, pool, approvals), sessions
}

type chanPrompter chan approval.Request

func (p chanPrompter) PromptApproval(_ context.Context, req approval.Request) error {
	p <- req
	return nil
}

func TestApproveCommand(t *testing.T) {
	approvals := approval.NewManager(time.Minute)
	r, _ := newTestRouterWith(t, approvals)

	for _, tc := range []struct {
		cmd     string
		allowed bool
	}{{"/approve", true}, {"/reject", false}} {
		p := make(chanPrompter, 1)
		ctx := approval.WithPrompter(approval.WithSession(context.Background(), sid), p)
		out := make(chan approval.Result, 1)
		go func() { out <- approvals.Wait(ctx, approval.Request{SessionID: sid}) }()
		id := (<-p).ID

		if reply, _ := r.Dispatch("other:chat", "/tmp", tc.cmd+" "+id); reply.Title != "审批未生效" {
			t.Fatalf("其他会话不应能审批: %+v", reply)
		}
		reply, ok := r.Dispatch(sid, "/tmp", "@qw-claw "+tc.cmd+" "+id)
		if !ok || reply.Title == "审批未生效" {
			t.Fatalf("unexpected reply: %+v", reply)
		}
		if res := <-out; res.Allowed != tc.allowed {
			t.Fatalf("%s 结果 = %+v", tc.cmd, res)
		}
		if reply, _ := r.Dispatch(sid, "/tmp", tc.cmd+" "+id); reply.Title != "审批未生效" {
			t.Fatalf("重复审批应提示未生效: %+v", reply)
		}
	}

	if reply, _ := r.Dispatch(sid, "/tmp", "/approve"); !strings.Contains(reply.Text, "任务 ID") {
		t.Fatalf("缺少 ID 时应提示用法: %+v", reply)
	}
}

func TestDispatchPassThrough(t *testing.T) {
	r, _ := newTestRouter(t)
	for _, text := range []string{"帮我写个脚本", "/data/home 下有什么", "/unknown", ""} {
		if _, ok := r.Dispatch(sid, "/tmp", text); ok {
			t.Errorf("%q 不应被识别为指令", text)
		}
	}
}

func TestModelCommand(t *testing.T) {
	r, sessions := newTestRouter(t)

	reply, ok := r.Dispatch(sid, "/tmp", "@qw-claw /model")
	if !ok || len(reply.Options) != 3 || !reply.Options[0].Selected || reply.Options[1].Command != "/model m2" {
		t.Fatalf("unexpected reply: %+v", reply)
	}

	r.Dispatch(sid, "/tmp", "/MODEL m3")
	if got := sessions.GetOrCreate(sid, "/tmp").Settings().Model; got != "m3" {
		t.Fatalf("model = %s", got)
	}

	reply, _ = r.Dispatch(sid, "/tmp", "/model nope")
	if !strings.Contains(reply.Text, "未知模型") || len(reply.Options) != 3 {
		t.Fatalf("unexpected reply: %+v", reply)
	}
	if got := sessions.GetOrCreate(sid, "/tmp").Settings().Model; got != "m3" {
		t.Fatalf("非法参数不应修改模型，model = %s", got)
	}
}

func TestModeCommand(t *testing.T) {
	r, sessions := newTestRouter(t)

	reply, _ := r.Dispatch(sid, "/tmp", "/mode")
	if len(reply.Options) != len(engine.Modes) || !reply.Options[1].Selected {
		t.Fatalf("unexpected reply: %+v", reply)
	}

	r.Dispatch(sid, "/tmp", "/mode plan")
	if got := sessions.GetOrCreate(sid, "/tmp").Settings().Mode; got != engine.ModePlan {
		t.Fatalf("mode = %s", got)
	}

	reply, _ = r.Dispatch(sid, "/tmp", "/mode slow")
	if !strings.Contains(reply.Text, "未知模式") {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestNewCommand(t *testing.T) {
	r, sessions := newTestRouter(t)

	r.Dispatch(sid, "/tmp", "/mode fast")
	old := sessions.GetOrCreate(sid, "/tmp")
	old.Append(schema.Message{Role: schema.RoleUser, Content: "hi"})

	r.Dispatch(sid, "/tmp", "/new")
	s := sessions.GetOrCreate(sid, "/tmp")
	if s == old || len(s.GetWorkingMemory(0)) != 0 {
		t.Fatal("/new 应清空历史")
	}
	if s.Settings().Mode != engine.ModeFast || s.WorkDir != "/tmp" {
		t.Fatalf("/new 应保留配置，got %+v", s.Settings())
	}
}

func TestCostCommand(t *testing.T) {
	r, sessions := newTestRouter(t)

	s := sessions.GetOrCreate(sid, "/tmp")
	s.RecordUsage(1200, 300, 0.0015)
	s.RecordUsage(800, 200, 0.0005)

	reply, ok := r.Dispatch(sid, "/tmp", "/cost")
	if !ok {
		t.Fatal("/cost 应被识别为指令")
	}
	for _, want := range []string{"输入 Token：2000", "输出 Token：500", "¥0.002000"} {
		if !strings.Contains(reply.Text, want) {
			t.Fatalf("reply 缺少 %q: %s", want, reply.Text)
		}
	}

	r.Dispatch(sid, "/tmp", "/new")
	if reply, _ := r.Dispatch(sid, "/tmp", "/cost"); !strings.Contains(reply.Text, "输入 Token：0") {
		t.Fatalf("/new 后账单应清零: %s", reply.Text)
	}
}

func TestPlainText(t *testing.T) {
	r, _ := newTestRouter(t)
	reply, _ := r.Dispatch(sid, "/tmp", "/model")
	text := reply.PlainText()
	if !strings.Contains(text, "● m1：/model m1") || !strings.Contains(text, "○ m2：/model m2") {
		t.Fatalf("plain text = %s", text)
	}

	help, _ := r.Dispatch(sid, "/tmp", "/help")
	if !strings.Contains(help.Text, "/model") || !strings.Contains(help.Text, "/new") {
		t.Fatalf("help = %s", help.Text)
	}
}
