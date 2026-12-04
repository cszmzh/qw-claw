// Package app 组装 claw 各子命令（run、serve）共用的组件：模型池、工具、MCP、子智能体、引擎与机器人服务
package app

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/tools"
	"github.com/joho/godotenv"
)

// LoadEnv 自动加载根目录的 .env（若不存在则静默忽略，不影响生产环境用真实环境变量）
func LoadEnv() {
	_ = godotenv.Load()
	if os.Getenv("API_KEY") == "" {
		log.Fatal("请先填写 API_KEY 环境变量")
	}
}

// BuildPool 根据配置初始化模型池（LLM_MESSAGE_FORMAT / LLM_MODEL / LLM_BASE_URL / LLM_MODELS），
// 并用 CostTracker 包裹每个真实 Provider，统计耗时、Token 与花费，引擎对此无感知
func BuildPool() *provider.Pool {
	pool, err := provider.NewPoolFromEnv()
	if err != nil {
		log.Fatalf("初始化 LLM Provider 失败: %v", err)
	}
	pool.Use(func(model string, next provider.LLMProvider) provider.LLMProvider {
		return observability.NewCostTracker(next, model)
	})
	return pool
}

// BuildEngine 组装 Tool Registry 与引擎，返回的 closer 用于关闭 MCP 会话
// approvals 为 nil 时不挂 Middleware（YOLO 模式，全权信任本地执行），此时 policy 不生效
func BuildEngine(pool *provider.Pool, approvals *approval.Manager, policy *approval.Policy, mcpPath string) (*engine.AgentEngine, func()) {
	// 命中策略的调用会挂起引擎协程，等待用户审批，超时自动拒绝
	newRegistry := func() tools.Registry {
		r := tools.NewRegistry()
		if approvals != nil {
			r.Use(approval.Middleware(approvals, policy))
		}
		return r
	}

	// 工作区由 Session 在运行时通过 ctx 传入
	registry := newRegistry()
	registry.Register(tools.NewReadFileTool())
	registry.Register(tools.NewWriteFileTool())
	registry.Register(tools.NewBashTool())
	registry.Register(tools.NewEditFileTool())
	registry.Register(tools.NewSkillTool())

	closeMCP := MountMCP(registry, mcpPath)

	eng := engine.NewAgentEngine(pool, registry)

	// 子智能体的注册表：与主智能体相同的内置工具，挂同一套审批 Middleware；
	// 不含 spawn_subagent，防止递归派生
	subRegistry := newRegistry()
	subRegistry.Register(tools.NewReadFileTool())
	subRegistry.Register(tools.NewWriteFileTool())
	subRegistry.Register(tools.NewBashTool())
	subRegistry.Register(tools.NewEditFileTool())
	subRegistry.Register(tools.NewSkillTool())
	registry.Register(tools.NewSubagentTool(eng, subRegistry))

	return eng, closeMCP
}

// MountMCP 读取 mcp.json（格式与 Cursor / CodeBuddy 一致）并挂载其中的工具，单个 Server 失败不影响启动
func MountMCP(registry tools.Registry, path string) func() {
	servers, err := tools.LoadMCPConfig(path)
	if err != nil {
		log.Printf("[MCP] 读取 %s 失败，跳过 MCP 工具挂载: %v\n", path, err)
	}

	var closers []func()
	for name, cfg := range servers {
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
		closers = append(closers, func() { _ = session.Close() })
		for _, t := range mcpTools {
			registry.Register(t)
		}
	}
	return func() {
		for _, c := range closers {
			c()
		}
	}
}
