package observability

import (
	"context"
	"log"
	"time"

	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
)

// PricingModel 各模型单价，单位：元 / 百万 Token。未登记的模型只统计 Token，花费记为 0
var PricingModel = map[string]struct {
	InputPrice  float64
	OutputPrice float64
}{
	// TODO：占位单价，请按实际计费标准填写
	"hy4-flash": {InputPrice: 1, OutputPrice: 4},
}

// Cost 按 PricingModel 计算一次调用的花费（元）
func Cost(model string, promptTokens, completionTokens int) float64 {
	price, ok := PricingModel[model]
	if !ok {
		return 0
	}
	return (float64(promptTokens)*price.InputPrice + float64(completionTokens)*price.OutputPrice) / 1_000_000
}

// Bill 会话累计账单
type Bill struct {
	PromptTokens     int
	CompletionTokens int
	CostCNY          float64
}

// UsageRecorder 接收 Tracker 上报的单次消耗，返回累计后的账单快照。
// 定义在本包中，避免 observability 反向依赖 engine
type UsageRecorder interface {
	RecordUsage(promptTokens, completionTokens int, costCNY float64) Bill
}

type recorderKey struct{}

// WithRecorder 将当前会话的记账器写入 ctx；Provider 被所有会话共享，只能在调用时按 ctx 记账
func WithRecorder(ctx context.Context, r UsageRecorder) context.Context {
	return context.WithValue(ctx, recorderKey{}, r)
}

func recorderFrom(ctx context.Context) (UsageRecorder, bool) {
	r, ok := ctx.Value(recorderKey{}).(UsageRecorder)
	return r, ok
}

// CostTracker 包裹真实 Provider 的装饰器：记录每次调用的耗时、Token 与花费，并计入当前会话
type CostTracker struct {
	next      provider.LLMProvider
	modelName string
}

var _ provider.LLMProvider = (*CostTracker)(nil)

func NewCostTracker(next provider.LLMProvider, modelName string) *CostTracker {
	return &CostTracker{next: next, modelName: modelName}
}

func (t *CostTracker) Generate(ctx context.Context, msgs []schema.Message, availableTools []schema.ToolDefinition) (*schema.Message, error) {
	startTime := time.Now()
	respMsg, err := t.next.Generate(ctx, msgs, availableTools)
	latency := time.Since(startTime)

	// 当前 Span 由 engine 创建（LLM.Thinking / LLM.Action），这里只补充模型维度的数据
	span := SpanFromContext(ctx)
	span.SetAttr("model", t.modelName)
	span.SetAttr("latency_ms", latency.Milliseconds())

	if err != nil {
		span.SetError(err)
		log.Printf("[Tracker] ❌ %s 调用失败，耗时: %v\n", t.modelName, latency)
		return respMsg, err
	}

	if respMsg == nil || respMsg.Usage == nil {
		log.Printf("[Tracker] ⚠️ %s 调用完成，但未返回 Usage 数据 | 耗时: %v\n", t.modelName, latency)
		return respMsg, nil
	}

	promptTokens := respMsg.Usage.PromptTokens
	completionTokens := respMsg.Usage.CompletionTokens
	cost := Cost(t.modelName, promptTokens, completionTokens)
	span.SetAttr("prompt_tokens", promptTokens)
	span.SetAttr("completion_tokens", completionTokens)
	span.SetAttr("cost_cny", cost)
	log.Printf("[Tracker] 📊 %s 调用完成 | 耗时: %v | 输入: %d tk | 输出: %d tk | 花费: ¥%.6f\n",
		t.modelName, latency, promptTokens, completionTokens, cost)

	if r, ok := recorderFrom(ctx); ok {
		bill := r.RecordUsage(promptTokens, completionTokens, cost)
		log.Printf("[Tracker] 💰 当前会话累计 | 输入: %d tk | 输出: %d tk | 花费: ¥%.6f\n",
			bill.PromptTokens, bill.CompletionTokens, bill.CostCNY)
	}

	return respMsg, nil
}
