// cmd/claw/agentops.go
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/cszmzh/qw-claw/internal/app"
	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
)

// runAgentOps 启动面向生产服务器的 ChatOps 运维机器人（飞书 / 企业微信）。
// 运维人格与排障 SOP 来自工作区的 AGENTS.md 与 .claw/skills，代码中不硬编码业务规则
func runAgentOps(args []string) {
	fs := flag.NewFlagSet("agentops", flag.ExitOnError)
	dirFlag := fs.String("dir", "workspace/ops", "被监控与运维的工作区目录，需包含 AGENTS.md")
	// plan 模式依赖 write_file 维护 PLAN.md / TODO.md，在运维策略下每次都要审批，因此默认 fast
	modeFlag := fs.String("mode", "fast", "新会话的默认模式 fast / think / plan，可在聊天中通过 /mode 切换")
	feishuAddrFlag := fs.String("feishu-addr", ":48080", "飞书事件回调的监听地址")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: claw agentops [选项]\n\n启动运维机器人：ops 审批策略，工作区须包含 AGENTS.md（与 serve 二选一运行）\n\n选项:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	app.LoadEnv()

	// 1. 锁定运维工作区：没有运维守则的目录不允许启动，避免 Agent 在无约束的环境下操作
	workDir, err := filepath.Abs(*dirFlag)
	if err != nil {
		log.Fatalf("解析工作区路径失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "AGENTS.md")); err != nil {
		log.Fatalf("工作区 %s 缺少 AGENTS.md 运维守则: %v", workDir, err)
	}

	mode, ok := engine.ParseMode(*modeFlag)
	if !ok {
		log.Fatalf("未知模式 %s，可选: fast / think / plan", *modeFlag)
	}

	// 2. 运维策略：文件改写、服务启停与杀进程都会挂起引擎，等待人类在聊天中审批
	log.Println("🛡️ 已启用运维审批策略：write_file / edit_file / nginx -s / systemctl / kill 均需审批")
	app.Serve(app.ServeConfig{
		Name:        "AgentOps",
		WorkDir:     workDir,
		Policy:      approval.OpsPolicy(),
		DefaultMode: mode.Mode,
		FeishuAddr:  *feishuAddrFlag,
	})
}
