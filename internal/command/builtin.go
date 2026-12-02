package command

import (
	"fmt"
	"slices"
	"strings"

	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/provider"
)

// NewRouter 创建注册了内置指令的路由
func NewRouter(sessions *engine.SessionManager, models *provider.Pool, approvals *approval.Manager) *Router {
	r := newRouter()
	b := &builtins{sessions: sessions, models: models, approvals: approvals}

	r.Register("model", "查看或切换模型，如 /model "+models.Default(), b.model)
	r.Register("mode", "查看或切换模式（fast / think / plan）", b.mode)
	r.Register("new", "新建会话，清空历史，保留当前模型与模式", b.newSession)
	r.Register("cost", "查看当前会话的 Token 消耗与花费", b.cost)
	r.Register("approve", "批准高危操作，如 /approve a1b2c3", b.approve)
	r.Register("reject", "拒绝高危操作，如 /reject a1b2c3", b.reject)
	r.Register("help", "查看可用指令", func(_, _, _ string) Reply {
		return Reply{Text: r.Help()}
	})
	return r
}

type builtins struct {
	sessions  *engine.SessionManager
	models    *provider.Pool
	approvals *approval.Manager
}

// currentModel 返回会话实际使用的模型，与引擎的回退逻辑保持一致
func (b *builtins) currentModel(s engine.Settings) string {
	if _, ok := b.models.Get(s.Model); ok {
		return s.Model
	}
	return b.models.Default()
}

func (b *builtins) model(sessionID, workDir, args string) Reply {
	session := b.sessions.GetOrCreate(sessionID, workDir)
	if args == "" {
		return b.modelChoices(session, "")
	}
	if !slices.Contains(b.models.Models(), args) {
		return b.modelChoices(session, fmt.Sprintf("未知模型：%s", args))
	}
	session.UpdateSettings(func(s *engine.Settings) { s.Model = args })
	return Reply{Text: fmt.Sprintf("✅ 已切换模型为 %s，下一条消息生效", args)}
}

func (b *builtins) modelChoices(session *engine.Session, tip string) Reply {
	current := b.currentModel(session.Settings())
	reply := Reply{Title: "切换模型", Text: joinLines(tip, "当前模型："+current)}
	for _, m := range b.models.Models() {
		reply.Options = append(reply.Options, Option{Label: m, Command: "/model " + m, Selected: m == current})
	}
	return reply
}

func (b *builtins) mode(sessionID, workDir, args string) Reply {
	session := b.sessions.GetOrCreate(sessionID, workDir)
	if args == "" {
		return b.modeChoices(session, "")
	}
	info, ok := engine.ParseMode(args)
	if !ok {
		return b.modeChoices(session, fmt.Sprintf("未知模式：%s", args))
	}
	session.UpdateSettings(func(s *engine.Settings) { s.Mode = info.Mode })
	return Reply{Text: fmt.Sprintf("✅ 已切换模式为 %s（%s），下一条消息生效", info.Mode, info.Desc)}
}

func (b *builtins) modeChoices(session *engine.Session, tip string) Reply {
	current := session.Settings().Mode.Info().Mode
	descs := make([]string, 0, len(engine.Modes))
	reply := Reply{Title: "切换模式"}
	for _, m := range engine.Modes {
		descs = append(descs, fmt.Sprintf("%s：%s", m.Mode, m.Desc))
		reply.Options = append(reply.Options, Option{Label: string(m.Mode), Command: "/mode " + string(m.Mode), Selected: m.Mode == current})
	}
	reply.Text = joinLines(tip, "当前模式："+string(current), strings.Join(descs, "\n"))
	return reply
}

func (b *builtins) newSession(sessionID, workDir, _ string) Reply {
	s := b.sessions.Reset(sessionID, workDir).Settings()
	return Reply{Text: fmt.Sprintf("🆕 已新建会话，历史已清空\n当前模型：%s，模式：%s", b.currentModel(s), s.Mode.Info().Mode)}
}

func (b *builtins) cost(sessionID, workDir, _ string) Reply {
	bill := b.sessions.GetOrCreate(sessionID, workDir).Bill()
	return Reply{Title: "会话账单", Text: fmt.Sprintf("输入 Token：%d（缓存 %d）\n输出 Token：%d\n累计花费：¥%.6f",
		bill.PromptTokens, bill.CachedTokens, bill.CompletionTokens, bill.CostCNY)}
}

func (b *builtins) approve(sessionID, _, args string) Reply {
	return b.resolve(sessionID, args, true)
}

func (b *builtins) reject(sessionID, _, args string) Reply {
	return b.resolve(sessionID, args, false)
}

// resolve 在机器人回调协程中执行，唤醒挂起等待审批的引擎协程
func (b *builtins) resolve(sessionID, id string, allowed bool) Reply {
	if id == "" {
		return Reply{Text: "请附带任务 ID，如 /approve a1b2c3"}
	}
	title, reason := "🚫 已拒绝", "人类管理员认为该操作存在风险，已拒绝执行"
	if allowed {
		title, reason = "✅ 已批准", ""
	}
	if err := b.approvals.Resolve(sessionID, id, allowed, reason); err != nil {
		return Reply{Title: "审批未生效", Text: fmt.Sprintf("任务 %s：%v（可能已超时或在其他会话中）", id, err)}
	}
	return Reply{Title: title, Text: "任务 ID：" + id}
}

func joinLines(lines ...string) string {
	return strings.Join(slices.DeleteFunc(lines, func(s string) bool { return s == "" }), "\n")
}
