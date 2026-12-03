package app

import (
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/command"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/robot/feishu"
	"github.com/cszmzh/qw-claw/internal/robot/wecom"
	"github.com/larksuite/oapi-sdk-go/v3/core/httpserverext"
)

// ServeConfig 机器人服务的配置
type ServeConfig struct {
	Name        string // 日志标识，如 "雪茄" / "雪茄/ops"
	WorkDir     string // 新会话的默认工作区，projects.json 与 mcp.json 也从这里读取
	Policy      *approval.Policy
	DefaultMode engine.Mode
	Model       string // 新会话的默认模型，须在 LLM_MODEL / LLM_MODELS 中；为空时取 LLM_MODEL
	FeishuAddr  string // 飞书回调监听地址，默认 ":48080"
}

// Serve 启动飞书 / 企业微信机器人服务，阻塞直到收到退出信号
func Serve(cfg ServeConfig) {
	if cfg.FeishuAddr == "" {
		cfg.FeishuAddr = ":48080"
	}
	log.Printf("🚀 正在启动 %s 机器人服务，工作区: %s\n", cfg.Name, cfg.WorkDir)

	// 1. 组装模型池、工具与引擎；高危操作挂起引擎协程，等待用户在聊天中审批
	pool := BuildPool()
	model := pool.Default()
	if cfg.Model != "" {
		if _, ok := pool.Get(cfg.Model); !ok {
			log.Fatalf("模型 %s 不在 LLM_MODEL / LLM_MODELS 中，可选: %v", cfg.Model, pool.Models())
		}
		model = cfg.Model
	}
	approvals := approval.NewManager(10 * time.Minute)
	eng, closeMCP := BuildEngine(pool, approvals, cfg.Policy, filepath.Join(cfg.WorkDir, "mcp.json"))
	defer closeMCP()

	// 会话工作区路由：projects.json 中未配置的会话使用默认工作区
	routes, err := engine.LoadWorkDirRoutes(filepath.Join(cfg.WorkDir, "projects.json"))
	if err != nil {
		log.Printf("[Workspace] 读取 projects.json 失败，所有会话使用默认工作区: %v\n", err)
	}
	engine.GlobalSessionMgr.SetWorkDirRoutes(routes)
	for id, dir := range routes {
		log.Printf("[Workspace] 会话 %s -> %s\n", id, dir)
	}

	// 2. 新会话的默认模型与模式，可在聊天中通过 /model、/mode 切换
	engine.GlobalSessionMgr.SetDefaults(engine.Settings{Model: model, Mode: cfg.DefaultMode})
	log.Printf("[Engine] 默认模型：%s，默认模式：%s，可选模型：%v\n", model, cfg.DefaultMode, pool.Models())

	cmds := command.NewRouter(engine.GlobalSessionMgr, pool, approvals)

	// 3. 读取机器人开关，按需启动对应服务
	feishuEnabled := os.Getenv("FEISHU_ENABLED") == "true"
	wecomEnabled := os.Getenv("WECOM_ENABLED") == "true"

	if !feishuEnabled && !wecomEnabled {
		log.Fatal("未启用任何机器人，请在 .env 中设置 FEISHU_ENABLED 或 WECOM_ENABLED 为 true")
	}

	// 飞书：HTTP 回调服务
	if feishuEnabled {
		bot := feishu.NewFeishuBot(eng, cmds, cfg.WorkDir)
		handler := httpserverext.NewEventHandlerFunc(bot.GetEventDispatcher())
		http.HandleFunc("/webhook/feishu/event", handler)

		go func() {
			log.Printf("🚀 飞书机器人已启动，正在监听 %s 端口\n", cfg.FeishuAddr)
			if err := http.ListenAndServe(cfg.FeishuAddr, nil); err != nil {
				log.Fatalf("飞书服务器启动失败: %v", err)
			}
		}()
	}

	// 企业微信：WebSocket 长连接服务
	var wecomBot *wecom.WecomBot
	if wecomEnabled {
		wecomBot = wecom.NewWecomBot(eng, cmds, cfg.WorkDir)
		wecomBot.Start()
		log.Println("🚀 企业微信机器人已启动")
	}

	// 4. 阻塞等待退出信号，优雅结束进程
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigChan
	log.Printf("收到退出信号 %v，正在关闭...\n", sig)

	if wecomBot != nil {
		wecomBot.Disconnect()
	}
	log.Println("程序已退出")
}
