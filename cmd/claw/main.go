// cmd/claw/main.go
package main

import (
	"context"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/tools"
	"log"
	"os"
)

func main() {
	// 确保已设置 API_KEY
	if os.Getenv("API_KEY") == "" {
		log.Fatal("请先导出 API_KEY 环境变量")
	}

	// 1. 获取工作区路径
	workDir, _ := os.Getwd()

	// 2. 初始化真实的 Provider 可以切换 NewClaudeProvider 或 NewOpenAIProvider，效果一致
	llmProvider := provider.NewOpenAIProvider("hy4-flash")

	// 3. 初始化 Tool Registry
	registry := tools.NewRegistry()

	// 4. 挂载工具
	readFileTool := tools.NewReadFileTool(workDir)
	registry.Register(readFileTool)

	// 5. 实例化并运行引擎，开启 EnableThinking = true (开启慢思考阶段！)
	eng := engine.NewAgentEngine(llmProvider, registry, workDir, false)

	// 6. 用户输入
	prompt := "看下当前目录下的 README 文件，介绍下这个项目是干嘛的？"

	err := eng.Run(context.Background(), prompt)
	if err != nil {
		log.Fatalf("引擎运行崩溃: %v", err)
	}
}
