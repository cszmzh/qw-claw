// Package eval 自动化评估：在隔离工作区中驱动 Agent 完成任务，再用脚本判卷并统计成本
package eval

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cszmzh/qw-claw/internal/engine"
)

// DefaultMaxTurns 用例未指定 MaxTurns 时的轮数上限
const DefaultMaxTurns = 15

// TestCase 一个需要 Agent 完成并可自动验证的独立任务
type TestCase struct {
	ID             string // 用例唯一标识，同时作为 Session ID 与工作区目录前缀
	Name           string // 用例名称
	SetupScript    string // 可选，Agent 运行前在工作区执行的 bash 脚本，用于准备靶机代码
	TaskPrompt     string // 发送给 Agent 的任务指令
	ValidateScript string // Agent 运行结束后在工作区执行的 bash 校验脚本，exit 0 视为通过
	MaxTurns       int    // 允许 Agent 尝试的最大轮数，超出算失败；<= 0 时使用 DefaultMaxTurns
}

// TestResult 单个用例的跑分结果
type TestResult struct {
	TestCaseID       string
	Passed           bool
	PromptTokens     int
	CompletionTokens int
	TotalCostCNY     float64
	DurationMs       int64
	WorkDir          string // 保留现场，可查看产物与 .claw/traces 下的执行链路
	ErrorMsg         string
}

// BenchmarkRunner 依次执行评测集。engine 的 Provider 需已挂载 CostTracker，否则账单为 0
type BenchmarkRunner struct {
	engine  *engine.AgentEngine
	model   string
	mode    engine.Mode
	baseDir string
}

// NewBenchmarkRunner 每个用例的工作区创建在 baseDir 下
func NewBenchmarkRunner(eng *engine.AgentEngine, model string, mode engine.Mode, baseDir string) *BenchmarkRunner {
	return &BenchmarkRunner{engine: eng, model: model, mode: mode, baseDir: baseDir}
}

// RunSuite 执行一组评测集，打印逐条结果与汇总报告
func (b *BenchmarkRunner) RunSuite(ctx context.Context, cases []TestCase) []TestResult {
	log.Println("==================================================")
	log.Printf("🚀 启动自动化 Harness Benchmark 评估 | 模型: %s | 模式: %s\n", b.model, b.mode)
	log.Println("==================================================")

	results := make([]TestResult, 0, len(cases))
	passed := 0
	var promptTokens, completionTokens int
	var totalCost float64

	for _, tc := range cases {
		log.Printf(">>> ⏳ 正在执行用例 [%s]: %s\n", tc.ID, tc.Name)
		res := b.runSingleTest(ctx, tc)
		results = append(results, res)

		if res.Passed {
			passed++
			log.Printf(">>> ✅ 用例 [%s] 通过 | 耗时: %dms | 花费: ¥%.6f\n", tc.ID, res.DurationMs, res.TotalCostCNY)
		} else {
			log.Printf(">>> ❌ 用例 [%s] 失败 | 耗时: %dms | 错误: %s\n", tc.ID, res.DurationMs, res.ErrorMsg)
		}
		log.Printf(">>> 📁 工作区: %s\n", res.WorkDir)

		promptTokens += res.PromptTokens
		completionTokens += res.CompletionTokens
		totalCost += res.TotalCostCNY
	}

	passRate := 0.0
	if len(cases) > 0 {
		passRate = float64(passed) / float64(len(cases)) * 100
	}
	log.Println("================ 🏆 跑分报告 ================")
	log.Printf("总用例数: %d | 通过数: %d | 通过率: %.2f%%\n", len(cases), passed, passRate)
	log.Printf("总消耗 | 输入: %d tk | 输出: %d tk | 花费: ¥%.6f\n", promptTokens, completionTokens, totalCost)
	log.Println("==================================================")
	return results
}

func (b *BenchmarkRunner) runSingleTest(ctx context.Context, tc TestCase) (res TestResult) {
	startTime := time.Now()
	res.TestCaseID = tc.ID
	defer func() { res.DurationMs = time.Since(startTime).Milliseconds() }()

	// 空脚本 exit 0，会让任何结果都判为通过
	if strings.TrimSpace(tc.ValidateScript) == "" {
		res.ErrorMsg = "用例缺少 ValidateScript"
		return res
	}

	// 1. 每个用例独占一个干净的工作区，互不干扰
	workDir := filepath.Join(b.baseDir, fmt.Sprintf("%s_%d", tc.ID, startTime.Unix()))
	res.WorkDir = workDir
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		res.ErrorMsg = fmt.Sprintf("创建工作区失败: %v", err)
		return res
	}

	// 2. 准备靶机
	if tc.SetupScript != "" {
		if out, err := runScript(ctx, workDir, tc.SetupScript); err != nil {
			res.ErrorMsg = fmt.Sprintf("靶机 Setup 失败: %v\n%s", err, out)
			return res
		}
	}

	// 3. 单独的 Session 负责隔离上下文，并接收 CostTracker 上报的账单
	session := engine.NewSession(tc.ID, workDir)
	session.UpdateSettings(func(s *engine.Settings) {
		*s = engine.Settings{Model: b.model, Mode: b.mode}
	})
	defer func() {
		bill := session.Bill()
		res.PromptTokens = bill.PromptTokens
		res.CompletionTokens = bill.CompletionTokens
		res.TotalCostCNY = bill.CostCNY
	}()

	// 4. 让 Agent 开始干活；不传 Reporter，避免工具过程刷屏
	maxTurns := tc.MaxTurns
	if maxTurns <= 0 {
		maxTurns = DefaultMaxTurns
	}
	if err := b.engine.Run(engine.WithMaxTurns(ctx, maxTurns), session, tc.TaskPrompt, nil, nil); err != nil {
		res.ErrorMsg = fmt.Sprintf("Agent 运行失败: %v", err)
		return res
	}

	// 5. 判卷：只看最终产物，不看 Agent 自己怎么说
	if out, err := runScript(ctx, workDir, tc.ValidateScript); err != nil {
		res.ErrorMsg = fmt.Sprintf("验证脚本未通过: %v\n%s", err, out)
		return res
	}
	res.Passed = true
	return res
}

func runScript(ctx context.Context, dir, script string) (string, error) {
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
