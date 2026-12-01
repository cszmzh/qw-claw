package provider

import (
	"os"
	"strings"
)

// Pool 维护可切换的模型列表，每个模型对应一个 LLMProvider
type Pool struct {
	models       []string
	defaultModel string
	providers    map[string]LLMProvider
}

// NewPoolFromEnv 根据环境变量构建模型池。
//
// 在 NewProviderFromEnv 的基础上新增：
//   - LLM_MODELS：可切换的模型列表，逗号分隔；LLM_MODEL 作为默认模型排在首位
//
// 所有模型共用 LLM_MESSAGE_FORMAT / LLM_BASE_URL / API_KEY
func NewPoolFromEnv() (*Pool, error) {
	defaultModel := strings.TrimSpace(os.Getenv("LLM_MODEL"))
	if defaultModel == "" {
		panic("请设置 LLM_MODEL 环境变量")
	}

	models := []string{defaultModel}
	for _, m := range strings.Split(os.Getenv("LLM_MODELS"), ",") {
		if m = strings.TrimSpace(m); m != "" && m != defaultModel {
			models = append(models, m)
		}
	}

	format := formatFromEnv()
	baseURL := strings.TrimSpace(os.Getenv("LLM_BASE_URL"))
	pool := &Pool{defaultModel: defaultModel, providers: make(map[string]LLMProvider, len(models))}
	for _, m := range models {
		if _, exists := pool.providers[m]; exists {
			continue
		}
		p, err := newProvider(format, m, baseURL)
		if err != nil {
			return nil, err
		}
		pool.models = append(pool.models, m)
		pool.providers[m] = p
	}
	return pool, nil
}

// NewPool 用现成的 Provider 构建只有一个模型的模型池
func NewPool(model string, p LLMProvider) *Pool {
	return &Pool{models: []string{model}, defaultModel: model, providers: map[string]LLMProvider{model: p}}
}

// Models 返回可切换的模型列表，默认模型在首位
func (p *Pool) Models() []string {
	return append([]string(nil), p.models...)
}

func (p *Pool) Default() string {
	return p.defaultModel
}

// Use 用装饰器包裹池中的每个 Provider（如成本统计），需在引擎开始调用前完成
func (p *Pool) Use(wrap func(model string, next LLMProvider) LLMProvider) {
	for model, llm := range p.providers {
		p.providers[model] = wrap(model, llm)
	}
}

func (p *Pool) Get(model string) (LLMProvider, bool) {
	llm, ok := p.providers[model]
	return llm, ok
}
