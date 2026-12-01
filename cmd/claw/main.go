// cmd/claw/main.go
package main

import (
	"context"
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
	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/robot/feishu"
	"github.com/cszmzh/qw-claw/internal/robot/wecom"
	"github.com/cszmzh/qw-claw/internal/tools"
	"github.com/joho/godotenv"
	"github.com/larksuite/oapi-sdk-go/v3/core/httpserverext"
)

func main() {
	// 自动加载根目录的 .env（若不存在则静默忽略，不影响生产环境用真实环境变量）
	_ = godotenv.Load()

	// 确保已设置 API_KEY
	if os.Getenv("API_KEY") == "" {
		log.Fatal("请先填写 API_KEY 环境变量")
	}

	// 1. 获取工作区路径
	workDir, _ := os.Getwd()
	workDir += "/workspace"

	// 2. 根据配置初始化 Provider（LLM_MESSAGE_FORMAT / LLM_MODEL / LLM_BASE_URL）
	// LLM_MODELS 配置可在聊天中通过 /model 切换的模型
	llmPool, err := provider.NewPoolFromEnv()
	if err != nil {
		log.Fatalf("初始化 LLM Provider 失败: %v", err)
	}
	// 用 CostTracker 包裹每个真实 Provider，统计耗时、Token 与花费，引擎对此无感知
	llmPool.Use(func(model string, next provider.LLMProvider) provider.LLMProvider {
		return observability.NewCostTracker(next, model)
	})

	// 3. 初始化 Tool Registry，并全局挂载高危操作审批 Middleware
	// 命中高危特征的调用会挂起引擎协程，等待用户在聊天中审批，超时自动拒绝
	approvals := approval.NewManager(10 * time.Minute)
	registry := tools.NewRegistry()
	registry.Use(approval.Middleware(approvals))

	// 4. 挂载工具（工作区由 Session 在运行时通过 ctx 传入）
	registry.Register(tools.NewReadFileTool())
	registry.Register(tools.NewWriteFileTool())
	registry.Register(tools.NewBashTool())
	registry.Register(tools.NewEditFileTool())

	// MCP 工具：读取 mcp.json，格式与 Cursor / CodeBuddy 一致
	mcpServers, err := tools.LoadMCPConfig(filepath.Join(workDir, "mcp.json"))
	if err != nil {
		log.Printf("[MCP] 读取 mcp.json 失败，跳过 MCP 工具挂载: %v\n", err)
	}
	for name, cfg := range mcpServers {
		if cfg.Disabled {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		mcpTools, session, err := tools.ConnectMCPServer(ctx, name, cfg)
		cancel()
		if err != nil {
			log.Printf("[MCP] %s 挂载失败，跳过: %v\n", name, err)
			continue
		}
		defer session.Close()
		for _, t := range mcpTools {
			registry.Register(t)
		}
	}

	// 会话工作区路由：projects.json 中未配置的会话使用默认 workspace
	routes, err := engine.LoadWorkDirRoutes(filepath.Join(workDir, "projects.json"))
	if err != nil {
		log.Printf("[Workspace] 读取 projects.json 失败，所有会话使用默认工作区: %v\n", err)
	}
	engine.GlobalSessionMgr.SetWorkDirRoutes(routes)
	for id, dir := range routes {
		log.Printf("[Workspace] 会话 %s -> %s\n", id, dir)
	}

	// 5. 实例化引擎；新会话的默认模型与模式来自 env，可在聊天中通过 /model、/mode 切换
	mode, ok := engine.ParseMode(os.Getenv("AGENT_MODE"))
	if !ok {
		mode = engine.ModeThink.Info()
	}
	engine.GlobalSessionMgr.SetDefaults(engine.Settings{Model: llmPool.Default(), Mode: mode.Mode})
	log.Printf("[Engine] 默认模型：%s，默认模式：%s，可选模型：%v\n", llmPool.Default(), mode.Mode, llmPool.Models())
	eng := engine.NewAgentEngine(llmPool, registry)

	// 子智能体的受限注册表：只读文件 + bash 搜索，不含写入类工具与 spawn_subagent 本身；
	// bash 仍可能执行高危命令，因此同样挂载审批 Middleware
	subRegistry := tools.NewRegistry()
	subRegistry.Use(approval.Middleware(approvals))
	subRegistry.Register(tools.NewReadFileTool())
	subRegistry.Register(tools.NewBashTool())
	registry.Register(tools.NewSubagentTool(eng, subRegistry))

	cmds := command.NewRouter(engine.GlobalSessionMgr, llmPool, approvals)

	// 6. 读取机器人开关，按需启动对应服务
	feishuEnabled := os.Getenv("FEISHU_ENABLED") == "true"
	wecomEnabled := os.Getenv("WECOM_ENABLED") == "true"

	if !feishuEnabled && !wecomEnabled {
		log.Fatal("未启用任何机器人，请在 .env 中设置 FEISHU_ENABLED 或 WECOM_ENABLED 为 true")
	}

	// 飞书：HTTP 回调服务
	if feishuEnabled {
		bot := feishu.NewFeishuBot(eng, cmds, workDir)
		handler := httpserverext.NewEventHandlerFunc(bot.GetEventDispatcher())
		http.HandleFunc("/webhook/feishu/event", handler)

		port := ":48080"
		go func() {
			log.Printf("🚀 飞书机器人已启动，正在监听 %s 端口\n", port)
			if err := http.ListenAndServe(port, nil); err != nil {
				log.Fatalf("飞书服务器启动失败: %v", err)
			}
		}()
	}

	// 企业微信：WebSocket 长连接服务
	var wecomBot *wecom.WecomBot
	if wecomEnabled {
		wecomBot = wecom.NewWecomBot(eng, cmds, workDir)
		wecomBot.Start()
		log.Println("🚀 企业微信机器人已启动")
	}

	// 7. 阻塞等待退出信号，优雅结束进程
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigChan
	log.Printf("收到退出信号 %v，正在关闭...\n", sig)

	if wecomBot != nil {
		wecomBot.Disconnect()
	}
	log.Println("程序已退出")
}
