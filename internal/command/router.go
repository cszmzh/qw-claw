// Package command 实现与平台无关的聊天指令（如 /model、/mode、/new）。
// 指令执行结果统一为 Reply，由各机器人渲染为卡片或文本。
package command

import (
	"fmt"
	"strings"
)

// Option 可选项。Command 是一条完整指令，卡片按钮点击后原样回传给 Dispatch 执行
type Option struct {
	Label    string
	Command  string
	Selected bool
}

// Reply 指令执行结果；Options 非空时渲染为选择卡片
type Reply struct {
	Title   string
	Text    string
	Options []Option
}

// PlainText 将 Reply 渲染为纯文本，供不支持卡片的平台兜底
func (r Reply) PlainText() string {
	var lines []string
	if r.Title != "" {
		lines = append(lines, r.Title)
	}
	if r.Text != "" {
		lines = append(lines, r.Text)
	}
	if len(r.Options) > 0 {
		lines = append(lines, "", "发送以下指令进行切换：")
		for _, opt := range r.Options {
			mark := "○"
			if opt.Selected {
				mark = "●"
			}
			lines = append(lines, fmt.Sprintf("%s %s：%s", mark, opt.Label, opt.Command))
		}
	}
	return strings.Join(lines, "\n")
}

// Handler 指令处理函数，args 为指令名之后的参数
type Handler func(sessionID, workDir, args string) Reply

type entry struct {
	desc    string
	handler Handler
}

// Router 指令路由，按注册顺序维护指令列表
type Router struct {
	cmds  map[string]entry
	order []string
}

func newRouter() *Router {
	return &Router{cmds: make(map[string]entry)}
}

// Register 注册指令，name 不带斜杠，如 "model"；重复注册会覆盖
func (r *Router) Register(name, desc string, h Handler) {
	if _, exists := r.cmds[name]; !exists {
		r.order = append(r.order, name)
	}
	r.cmds[name] = entry{desc: desc, handler: h}
}

// Dispatch 执行指令；返回 false 表示不是已注册指令，应交给引擎处理
func (r *Router) Dispatch(sessionID, workDir, text string) (Reply, bool) {
	fields := strings.Fields(text)
	// 群聊消息会带 @机器人 前缀
	for len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
		fields = fields[1:]
	}
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return Reply{}, false
	}

	e, ok := r.cmds[strings.ToLower(strings.TrimPrefix(fields[0], "/"))]
	if !ok {
		return Reply{}, false
	}
	return e.handler(sessionID, workDir, strings.Join(fields[1:], " ")), true
}

// Help 列出全部已注册指令
func (r *Router) Help() string {
	lines := []string{"我是雪茄，一个由驾驭工程驱动的 AI 助手。", "可用指令："}
	for _, name := range r.order {
		lines = append(lines, fmt.Sprintf("/%s：%s", name, r.cmds[name].desc))
	}
	return strings.Join(lines, "\n")
}
