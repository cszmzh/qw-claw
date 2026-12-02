package approval

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

// TerminalPrompter 在终端上询问 y/N，供 CLI 模式下的高危操作审批使用
type TerminalPrompter struct {
	m   *Manager
	in  *bufio.Reader
	out io.Writer
	// 并发工具可能同时触发审批，而终端只有一个输入流，必须逐个询问
	mu sync.Mutex
}

func NewTerminalPrompter(m *Manager, in io.Reader, out io.Writer) *TerminalPrompter {
	return &TerminalPrompter{m: m, in: bufio.NewReader(in), out: out}
}

// PromptApproval 立即返回，由独立协程读取输入后 Resolve，保留 Manager.Wait 的超时与取消语义
func (p *TerminalPrompter) PromptApproval(_ context.Context, req Request) error {
	go p.ask(req)
	return nil
}

func (p *TerminalPrompter) ask(req Request) {
	p.mu.Lock()
	defer p.mu.Unlock()

	fmt.Fprintf(p.out, "\n⚠️  高危操作审批（任务 ID：%s）\n   工具：%s\n   参数：%s\n是否放行？[y/N]: ",
		req.ID, req.ToolName, req.Args)
	// 读到 EOF 时 line 为空，按拒绝处理
	line, _ := p.in.ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	allowed := answer == "y" || answer == "yes"

	reason := ""
	if !allowed {
		reason = "用户在终端拒绝了该高危操作"
	}
	if err := p.m.Resolve(req.SessionID, req.ID, allowed, reason); err != nil {
		fmt.Fprintf(p.out, "审批未生效（任务 %s）：%v（可能已超时）\n", req.ID, err)
	}
}

var _ Prompter = (*TerminalPrompter)(nil)
