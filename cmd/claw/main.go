package main

import (
	"context"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/schema"
	"log"
	"os"
)

type mockProvider struct {
	turn int
}

// 模拟大模型响应
func (m *mockProvider) Generate(ctx context.Context, msgs []schema.Message, _ []schema.ToolDefinition) (*schema.Message, error) {
	m.turn++
	if m.turn == 1 {
		return &schema.Message{
			Role:    schema.RoleAssistant,
			Content: "我想看下当前目录有什么文件",
			ToolCalls: []schema.ToolCall{
				{ID: "123", Name: "bash", Arguments: []byte(`{"command": "ls -la"}`)},
			},
		}, nil
	}

	return &schema.Message{
		Role:    schema.RoleAssistant,
		Content: "我看到了文件列表，里面包含 tencent.txt，任务完成！",
	}, nil
}

// 模拟 Tool Registry
type mockRegistry struct{}

func (m *mockRegistry) GetAvailableTools() []schema.ToolDefinition { return nil }
func (m *mockRegistry) Execute(ctx context.Context, call schema.ToolCall) schema.ToolResult {
	return schema.ToolResult{
		ToolCallID: call.ID,
		Output:     "-rw-r--r--  1 user group  234 Oct 24 10:00 tencent.txt\\n",
		IsError:    false,
	}
}

func main() {
	fmt.Println("qw-claw 启动入口...")

	workDir, _ := os.Getwd()

	p := &mockProvider{}
	r := &mockRegistry{}

	eng := engine.NewAgentEngine(p, r, workDir)

	err := eng.Run(context.Background(), " 检查当前目录文件")
	if err != nil {
		log.Fatalf("错误：%v", err)
	}

	// TODO: 1. 初始化模型 Provider

	// TODO: 2. 初始化 Tool Registry

	// TODO: 3. 初始化上下文管理器

	// TODO: 4. 组装并启动核心 Engine

	log.Println("加载完毕")
}
