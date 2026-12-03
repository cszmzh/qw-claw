// cmd/claw/serve.go
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/cszmzh/qw-claw/internal/app"
	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
)

// runServe 启动飞书 / 企业微信机器人常驻服务。
// 任务规则全部来自工作区的 AGENTS.md 与 .claw/skills，代码中不硬编码业务规则；
// 新增一类任务只需新建 workspace/<名字>/AGENTS.md，再执行 claw serve <名字>
func runServe(args []string) {
	// flag 遇到第一个非选项参数就停止解析，工作区名只能写在最前面
	name := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}

	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dirFlag := fs.String("dir", "", "工作区目录，优先于工作区名；默认 workspace 或 workspace/<工作区名>")
	modelFlag := fs.String("model", "", "新会话的默认模型，须在 LLM_MODEL / LLM_MODELS 中，默认 LLM_MODEL")
	modeFlag := fs.String("mode", "", "新会话的默认模式 fast / think / plan，默认取 AGENT_MODE，未设置时为 fast")
	policyFlag := fs.String("policy", "", "审批策略 default / ops；未指定时，工作区名与策略同名则用该策略，否则用 default")
	feishuAddrFlag := fs.String("feishu-addr", ":48080", "飞书事件回调的监听地址")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: claw serve [工作区名] [选项]\n\n"+
			"启动飞书 / 企业微信机器人服务，开关由 FEISHU_ENABLED / WECOM_ENABLED 控制。\n"+
			"指定工作区名时使用 workspace/<工作区名>，该目录须包含 AGENTS.md。\n\n选项:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "多余的参数 %v，工作区名只能写在选项之前\n\n", fs.Args())
		fs.Usage()
		os.Exit(2)
	}

	policyName := *policyFlag
	if policyName == "" {
		policyName = "default"
		if _, ok := approval.PolicyByName(name); ok {
			policyName = name
		}
	}
	policy, ok := approval.PolicyByName(policyName)
	if !ok {
		log.Fatalf("未知审批策略 %s，可选: default / ops", policyName)
	}

	app.LoadEnv()

	mode, ok := engine.ParseMode(*modeFlag)
	if *modeFlag == "" {
		if mode, ok = engine.ParseMode(os.Getenv("AGENT_MODE")); !ok {
			mode = engine.ModeFast.Info()
		}
	} else if !ok {
		log.Fatalf("未知模式 %s，可选: fast / think / plan", *modeFlag)
	}

	dir := *dirFlag
	if dir == "" {
		dir = filepath.Join("workspace", name)
	}
	workDir, err := filepath.Abs(dir)
	if err != nil {
		log.Fatalf("解析工作区路径失败: %v", err)
	}
	// 指定了专用工作区时，没有守则的目录不允许启动，避免 Agent 在无约束的环境下操作
	if name != "" || *dirFlag != "" {
		if _, err := os.Stat(filepath.Join(workDir, "AGENTS.md")); err != nil {
			log.Fatalf("工作区 %s 缺少 AGENTS.md: %v", workDir, err)
		}
	}

	label := "雪茄"
	if name != "" {
		label = "雪茄/" + name
	}
	log.Printf("🛡️ 审批策略：%s\n", policyName)
	app.Serve(app.ServeConfig{
		Name:        label,
		WorkDir:     workDir,
		Policy:      policy,
		DefaultMode: mode.Mode,
		Model:       *modelFlag,
		FeishuAddr:  *feishuAddrFlag,
	})
}
