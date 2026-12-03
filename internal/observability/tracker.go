package observability

import (
	"context"
	"log"
	"time"

	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
)

// Cost 按模型参数里的单价计算一次调用的花费（元）。
// cachedTokens 是 promptTokens 中命中缓存的数量；接口没返回时为 0，整段输入按输入单价计
func Cost(model string, promptTokens, cachedTokens, completionTokens int) float64 {
	spec, ok := provider.Models[model]
	if !ok {
		return 0
	}
	price := spec.Price
	if cachedTokens < 0 {
		cachedTokens = 0
	}
	if cachedTokens > promptTokens {
		cachedTokens = promptTokens
	}
	freshTokens := promptTokens - cachedTokens
	return (float64(cachedTokens)*price.CacheInput +
		float64(freshTokens)*price.Input +
		float64(completionTokens)*price.Output) / 1_000_000
}

// Bill 会话累计账单
type Bill struct {
	PromptTokens     int
	CachedTokens     int // 输入中命中缓存的部分，已计入 PromptTokens
	CompletionTokens int
	CostCNY          float64
}

// UsageRecorder 接收 Tracker 上报的单次消耗，返回累计后的账单快照。
// 定义在本包中，避免 observability 反向依赖 engine
type UsageRecorder interface {
	RecordUsage(promptTokens, cachedTokens, completionTokens int, costCNY float64) Bill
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
		log.Printf("[Tracker] ❌ %s 调用失败，耗时: %v: %v\n", t.modelName, latency, err)
		return respMsg, err
	}

	if respMsg == nil || respMsg.Usage == nil {
		log.Printf("[Tracker] ⚠️ %s 调用完成，但未返回 Usage 数据 | 耗时: %v\n", t.modelName, latency)
		return respMsg, nil
	}

	promptTokens := respMsg.Usage.PromptTokens
	cachedTokens := respMsg.Usage.CachedTokens
	completionTokens := respMsg.Usage.CompletionTokens
	cost := Cost(t.modelName, promptTokens, cachedTokens, completionTokens)
	span.SetAttr("prompt_tokens", promptTokens)
	span.SetAttr("cached_tokens", cachedTokens)
	span.SetAttr("completion_tokens", completionTokens)
	span.SetAttr("cost_cny", cost)
	log.Printf("[Tracker] 📊 %s 调用完成 | 耗时: %v | 输入: %d tk（缓存 %d） | 输出: %d tk | 花费: ¥%.6f\n",
		t.modelName, latency, promptTokens, cachedTokens, completionTokens, cost)

	if r, ok := recorderFrom(ctx); ok {
		bill := r.RecordUsage(promptTokens, cachedTokens, completionTokens, cost)
		log.Printf("[Tracker] 💰 当前会话累计 | 输入: %d tk（缓存 %d） | 输出: %d tk | 花费: ¥%.6f\n",
			bill.PromptTokens, bill.CachedTokens, bill.CompletionTokens, bill.CostCNY)
	}

	return respMsg, nil
}
