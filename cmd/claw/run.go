// cmd/claw/run.go
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cszmzh/qw-claw/internal/app"
	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
)

// runTask 在本地工作区执行一次性任务，返回进程退出码
func runTask(args []string) int {
	// 命令行参数解析
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	promptFlag := fs.String("prompt", "", "要交给 Agent 执行的任务描述，也可直接写在参数末尾")
	dirFlag := fs.String("dir", ".", "Agent 运行的工作区目录路径")
	sessionFlag := fs.String("session", "cli_default_session", "会话 ID，用于 Trace 文件命名与审批隔离（会话不落盘，暂不支持断点续传）")
	modelFlag := fs.String("model", "", "使用的模型，须在 LLM_MODEL / LLM_MODELS 中，默认 LLM_MODEL")
	modeFlag := fs.String("mode", "", "运行模式 fast / think / plan，默认取 AGENT_MODE，未设置时为 fast")
	maxTurnsFlag := fs.Int("max-turns", 0, "最大轮数，超出后强制终止；0 表示不限制")
	yoloFlag := fs.Bool("yolo", false, "跳过高危操作审批，全权信任本地执行")
	policyFlag := fs.String("policy", "default", "审批策略 default / ops；ops 下文件改写与服务启停均需审批")
	quietFlag := fs.Bool("quiet", false, "隐藏引擎日志，只保留终端 Reporter 输出")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: claw run -prompt \"你的任务描述\" [选项]\n\n选项:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	prompt := strings.TrimSpace(*promptFlag)
	if prompt == "" {
		prompt = strings.TrimSpace(strings.Join(fs.Args(), " "))
	}
	if prompt == "" {
		fs.Usage()
		return 2
	}

	policy, ok := approval.PolicyByName(*policyFlag)
	if !ok {
		fmt.Fprintf(os.Stderr, "未知审批策略 %s，可选: default / ops\n", *policyFlag)
		return 2
	}

	if *quietFlag {
		log.SetOutput(io.Discard)
	}
	app.LoadEnv()

	// 解析工作区绝对路径
	workDir, err := filepath.Abs(*dirFlag)
	if err != nil {
		log.Fatalf("解析工作区路径失败: %v", err)
	}
	if fi, err := os.Stat(workDir); err != nil || !fi.IsDir() {
		fmt.Fprintf(os.Stderr, "工作区 %s 不存在或不是目录\n", workDir)
		return 2
	}

	// 初始化模型池与运行配置
	pool := app.BuildPool()
	model := pool.Default()
	if *modelFlag != "" {
		if _, ok := pool.Get(*modelFlag); !ok {
			fmt.Fprintf(os.Stderr, "模型 %s 不在 LLM_MODEL / LLM_MODELS 中，可选: %v\n", *modelFlag, pool.Models())
			return 2
		}
		model = *modelFlag
	}
	mode, ok := engine.ParseMode(*modeFlag)
	if *modeFlag == "" {
		if mode, ok = engine.ParseMode(os.Getenv("AGENT_MODE")); !ok {
			mode = engine.ModeFast.Info()
		}
	} else if !ok {
		fmt.Fprintf(os.Stderr, "未知模式 %s，可选: fast / think / plan\n", *modeFlag)
		return 2
	}

	// 组装工具与引擎，YOLO 模式下不挂载 Middleware
	var approvals *approval.Manager
	if !*yoloFlag {
		approvals = approval.NewManager(10 * time.Minute)
	}
	eng, closeMCP := app.BuildEngine(pool, approvals, policy, filepath.Join(workDir, "mcp.json"))
	defer closeMCP()

	fmt.Println("==================================================")
	fmt.Println("🚀 启动雪茄 CLI 引擎...")
	fmt.Printf("📁 锁定工作区: %s\n", workDir)
	fmt.Printf("🧠 模型: %s | 模式: %s | 审批: %s\n", model, mode.Mode, approvalLabel(*yoloFlag, *policyFlag))
	fmt.Println("==================================================")

	// 独立会话承载上下文，并接收 CostTracker 上报的账单
	sess := engine.NewSession(*sessionFlag, workDir)
	sess.UpdateSettings(func(s *engine.Settings) {
		*s = engine.Settings{Model: model, Mode: mode.Mode}
	})

	// Ctrl+C 或 SIGTERM 取消 ctx：当前请求返回后引擎退出，尚未完成的审批视为拒绝
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if approvals != nil {
		ctx = approval.WithPrompter(approval.WithSession(ctx, sess.ID), approval.NewTerminalPrompter(approvals, os.Stdin, os.Stdout))
	}
	ctx = engine.WithMaxTurns(ctx, *maxTurnsFlag)

	fmt.Printf("\n🎯 收到任务: %s\n", prompt)

	// 启动 Main Loop；Trace 由引擎在 Run 结束时导出到 <workDir>/.claw/traces
	start := time.Now()
	runErr := eng.Run(ctx, sess, prompt, nil, engine.NewTerminalReporter())

	bill := sess.Bill()
	fmt.Println("\n==================================================")
	if runErr != nil {
		fmt.Printf("💥 引擎运行失败: %v\n", runErr)
	} else {
		fmt.Println("✨ 任务圆满结束")
	}
	fmt.Printf("⏱️  总耗时: %v\n", time.Since(start).Round(time.Millisecond))
	fmt.Printf("💰 会话累计消耗: ¥%.6f | Token: 输入 %d（缓存 %d）, 输出 %d\n", bill.CostCNY, bill.PromptTokens, bill.CachedTokens, bill.CompletionTokens)
	fmt.Println("==================================================")

	if runErr != nil {
		return 1
	}
	return 0
}

func approvalLabel(yolo bool, policy string) string {
	if yolo {
		return "YOLO（跳过）"
	}
	return "终端 y/N 确认（" + policy + " 策略）"
}
