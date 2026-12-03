package provider

// Model 单个模型的参数。价格单位是元 / 百万 Token，窗口单位是 token。
type Model struct {
	Price Price
	Limit Limit
}

// Price 单价。未登记的模型只统计 Token，花费记为 0。
type Price struct {
	CacheInput float64 // 输入里命中缓存的部分
	Input      float64 // 未命中缓存的输入
	Output     float64 // 输出
}

// Limit 上下文窗口。Context 是输入加输出的总窗口，Input 是提示词上限，Output 是单次回复上限。
type Limit struct {
	Context int
	Input   int
	Output  int
}

// FallbackPromptBudget 是目录里没有窗口时使用的提示词预算。
const FallbackPromptBudget = 128000

// PromptBudget 返回压缩所用的提示词预算：优先 Input，其次 Context，都没有则用兜底值。
func PromptBudget(model string) int {
	spec, ok := Models[model]
	if ok {
		if spec.Limit.Input > 0 {
			return spec.Limit.Input
		}
		if spec.Limit.Context > 0 {
			return spec.Limit.Context
		}
	}
	return FallbackPromptBudget
}

// Models 按模型名登记的参数。
var Models = map[string]Model{
	"hy4-flash": {
		Price: Price{CacheInput: 0.02, Input: 0.5, Output: 2},
		Limit: Limit{Context: 1048576, Input: 983040, Output: 65536},
	},
	"hy4": {
		Price: Price{CacheInput: 0.3, Input: 6, Output: 18},
		Limit: Limit{Context: 1048576, Input: 983040, Output: 65536},
	},
}
