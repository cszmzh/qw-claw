// cmd/claw/run.go
package main

import (
	"bufio"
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
	"github.com/cszmzh/qw-claw/internal/command"
	"github.com/cszmzh/qw-claw/internal/engine"
)

// runTask 在本地工作区执行任务，返回进程退出码。
// 给出任务描述时执行一次后退出；未给出且 stdin 是终端时进入交互模式，同一会话持续输入
func runTask(args []string) int {
	// 命令行参数解析
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	promptFlag := fs.String("prompt", "", "要交给 Agent 执行的任务描述，也可直接写在参数末尾；省略时进入交互模式")
	dirFlag := fs.String("dir", ".", "Agent 运行的工作区目录路径")
	sessionFlag := fs.String("session", "cli_default_session", "会话 ID，用于 Trace 文件命名与审批隔离（会话不落盘，暂不支持断点续传）")
	modelFlag := fs.String("model", "", "使用的模型，须在 LLM_MODEL / LLM_MODELS 中，默认 LLM_MODEL")
	modeFlag := fs.String("mode", "", "运行模式 fast / think / plan，默认取 AGENT_MODE，未设置时为 fast")
	maxTurnsFlag := fs.Int("max-turns", 0, "单次任务的最大轮数，超出后强制终止；0 表示不限制")
	yoloFlag := fs.Bool("yolo", false, "跳过高危操作审批，全权信任本地执行")
	policyFlag := fs.String("policy", "default", "审批策略 default / ops；ops 下文件改写与服务启停均需审批")
	quietFlag := fs.Bool("quiet", false, "隐藏引擎日志，只保留终端 Reporter 输出")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: claw run [选项] [任务描述]\n\n"+
			"给出任务描述时执行一次后退出；省略时在终端进入交互模式，可持续输入并使用 /model、/mode 等指令。\n\n选项:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	prompt := strings.TrimSpace(*promptFlag)
	if prompt == "" {
		prompt = strings.TrimSpace(strings.Join(fs.Args(), " "))
	}
	interactive := prompt == ""
	if interactive && !stdinIsTerminal() {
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

	// 会话由 SessionManager 承载，/model、/new 等指令按会话 ID 修改同一份配置与历史
	sessions := engine.NewSessionManager()
	sessions.SetDefaults(engine.Settings{Model: model, Mode: mode.Mode})

	// 审批的 y/N 与交互模式的输入共用一个缓冲读取器，避免两边各自预读吞掉对方的输入
	stdin := bufio.NewReader(os.Stdin)
	base := engine.WithMaxTurns(context.Background(), *maxTurnsFlag)
	if approvals != nil {
		base = approval.WithPrompter(approval.WithSession(base, *sessionFlag), approval.NewTerminalPrompter(approvals, stdin, os.Stdout))
	}

	cli := &cliRunner{
		eng:       eng,
		sessions:  sessions,
		commands:  command.NewRouter(sessions, pool, approvals),
		reporter:  engine.NewTerminalReporter(),
		sessionID: *sessionFlag,
		workDir:   workDir,
	}
	if interactive {
		cli.loop(base, stdin)
		return 0
	}

	// Ctrl+C 或 SIGTERM 取消 ctx：当前请求返回后引擎退出，尚未完成的审批视为拒绝
	ctx, stop := signal.NotifyContext(base, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fmt.Printf("\n🎯 收到任务: %s\n", prompt)

	// 启动 Main Loop；Trace 由引擎在 Run 结束时导出到 <workDir>/.claw/traces
	start := time.Now()
	runErr := eng.Run(ctx, cli.session(), prompt, nil, cli.reporter)

	fmt.Println("\n==================================================")
	if runErr != nil {
		fmt.Printf("💥 引擎运行失败: %v\n", runErr)
	} else {
		fmt.Println("✨ 任务圆满结束")
	}
	fmt.Printf("⏱️  总耗时: %v\n", time.Since(start).Round(time.Millisecond))
	cli.printBill()
	fmt.Println("==================================================")

	if runErr != nil {
		return 1
	}
	return 0
}

type cliRunner struct {
	eng       *engine.AgentEngine
	sessions  *engine.SessionManager
	commands  *command.Router
	reporter  engine.Reporter
	sessionID string
	workDir   string
}

// session 每次重新获取：/new 会以同一 ID 换成新的 Session
func (c *cliRunner) session() *engine.Session {
	return c.sessions.GetOrCreate(c.sessionID, c.workDir)
}

func (c *cliRunner) printBill() {
	bill := c.session().Bill()
	fmt.Printf("💰 会话累计消耗: ¥%.6f | Token: 输入 %d（缓存 %d）, 输出 %d\n", bill.CostCNY, bill.PromptTokens, bill.CachedTokens, bill.CompletionTokens)
}

// loop 逐行读取输入：斜杠指令交给 command.Router，其余作为任务在同一会话上执行
func (c *cliRunner) loop(ctx context.Context, in *bufio.Reader) {
	fmt.Println("\n💬 交互模式：输入任务后回车执行，/help 查看指令，/exit 或 Ctrl+D 退出；任务执行中按 Ctrl+C 中断")
	defer c.printBill()
	for {
		fmt.Print("\n> ")
		line, err := in.ReadString('\n')
		text := strings.TrimSpace(line)
		if err != nil && text == "" {
			fmt.Println()
			return
		}
		if text == "" {
			continue
		}

		switch strings.ToLower(strings.Fields(text)[0]) {
		case "/exit", "/quit":
			return
		case "/approve", "/reject":
			// 提示符出现时没有挂起的审批，高危操作在执行过程中直接以 y/N 确认
			fmt.Println("终端模式下高危操作在执行时以 y/N 确认，无需 /approve 或 /reject")
			continue
		}
		if reply, ok := c.commands.Dispatch(c.sessionID, c.workDir, text); ok {
			fmt.Println(reply.PlainText())
			continue
		}

		start := time.Now()
		interrupted, runErr := c.runInterruptible(ctx, text)
		switch {
		case interrupted:
			fmt.Println("\n⏹️  任务已中断")
		case runErr != nil:
			fmt.Printf("\n💥 引擎运行失败: %v\n", runErr)
		}
		fmt.Printf("⏱️  耗时: %v\n", time.Since(start).Round(time.Millisecond))
	}
}

// runInterruptible 执行一次任务，期间第一次 Ctrl+C 只取消本次任务，第二次直接退出进程
func (c *cliRunner) runInterruptible(parent context.Context, prompt string) (interrupted bool, err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-sig:
			fmt.Println("\n收到 Ctrl+C，正在中断当前任务，再按一次强制退出...")
			cancel()
		case <-done:
			return
		}
		select {
		case <-sig:
			os.Exit(130)
		case <-done:
		}
	}()

	err = c.eng.Run(ctx, c.session(), prompt, nil, c.reporter)
	return ctx.Err() != nil, err
}

func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func approvalLabel(yolo bool, policy string) string {
	if yolo {
		return "YOLO（跳过）"
	}
	return "终端 y/N 确认（" + policy + " 策略）"
}
