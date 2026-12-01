// cmd/bench/main.go
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/eval"
	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/tools"
	"github.com/joho/godotenv"
)

// 微型评测集：每个用例自带靶机、考题与判卷脚本
var testcases = []eval.TestCase{
	{
		ID:             "test_001_edit",
		Name:           "测试模糊替换工具的准确性",
		SetupScript:    `echo '{"name": "qw-claw", "version": "v1.0.0"}' > config.json`,
		TaskPrompt:     `当前目录下有一个 config.json。请你使用 edit_file 工具，将其中的 version 从 v1.0.0 改为 v2.0.0。不要做其他多余操作。`,
		ValidateScript: `grep '"version": "v2.0.0"' config.json`,
		MaxTurns:       5,
	},
	{
		ID:   "test_002_code_gen",
		Name: "测试代码阅读与创建新文件的综合能力",
		// 提前初始化独立 module，Agent 跑分期间也能自己执行 go test 自检
		SetupScript: `go mod init bench >/dev/null 2>&1
cat > math.go <<'EOF'
package math

func Multiply(a, b int) int {
	return a * b
}
EOF`,
		TaskPrompt: `当前目录下有一个 math.go。请你仔细阅读它，然后在同级目录下，帮我写一个规范的单元测试文件 math_test.go，用来测试 Multiply 函数。请务必包含正常的测试用例。`,
		// 必须真的写出测试文件，且测试能跑通
		ValidateScript: `test -f math_test.go && go test -v ./...`,
		MaxTurns:       10,
	},
}

func main() {
	modelFlag := flag.String("model", "", "参与跑分的模型，默认使用 LLM_MODEL")
	flag.Parse()

	_ = godotenv.Load()
	if os.Getenv("API_KEY") == "" {
		log.Fatal("请先填写 API_KEY 环境变量进行跑分测试")
	}

	pool, err := provider.NewPoolFromEnv()
	if err != nil {
		log.Fatalf("初始化 LLM Provider 失败: %v", err)
	}
	pool.Use(func(model string, next provider.LLMProvider) provider.LLMProvider {
		return observability.NewCostTracker(next, model)
	})

	model := pool.Default()
	if *modelFlag != "" {
		if _, ok := pool.Get(*modelFlag); !ok {
			log.Fatalf("模型 %s 不在 LLM_MODEL / LLM_MODELS 中，可选: %v", *modelFlag, pool.Models())
		}
		model = *modelFlag
	}
	mode, ok := engine.ParseMode(os.Getenv("AGENT_MODE"))
	if !ok {
		mode = engine.ModeFast.Info()
	}

	// 跑分无人值守，不挂审批 Middleware；也不挂 MCP 与子智能体，只考核四大原语
	registry := tools.NewRegistry()
	registry.Register(tools.NewReadFileTool())
	registry.Register(tools.NewWriteFileTool())
	registry.Register(tools.NewBashTool())
	registry.Register(tools.NewEditFileTool())
	eng := engine.NewAgentEngine(pool, registry)

	cwd, _ := os.Getwd()
	baseDir := filepath.Join(cwd, "workspace", "bench")

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	runner := eval.NewBenchmarkRunner(eng, model, mode.Mode, baseDir)
	for _, r := range runner.RunSuite(ctx, testcases) {
		if !r.Passed {
			stop()
			os.Exit(1)
		}
	}
}
