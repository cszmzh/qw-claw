package schema

import "encoding/json"

// 角色
type Role string

const (
	RoleSystem    Role = "system"    // 系统提示词，确立 Agent 性格、红线
	RoleUser      Role = "user"      // 用户输入和工具执行的返回结果（Observation）
	RoleAssistant Role = "assistant" // 模型输出，包含推理（Reasoning）和工具调用（ToolCall）
)

type Message struct {
	Role    Role   `json:"Role"`
	Content string `json:"content"` // 纯文本内容
	// 用户随消息附带的图片，只在用户消息上使用
	Images []Image `json:"images,omitempty"`

	// 决定是否要调用工具（要支持并行）
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`

	// 某个工具响应，让模型知道上下文关联
	ToolCallID string `json:"tool_call_id,omitempty"`

	// 模型回复携带的本次调用 Token 消耗；只用于统计，不参与请求翻译
	Usage *Usage `json:"usage,omitempty"`
}

// Image 一张内联图片
type Image struct {
	MIME string `json:"mime"` // image/jpeg、image/png、image/gif、image/webp
	Data string `json:"data"` // 纯 base64，不带 data: 前缀
}

// Usage 记录单次大模型 API 调用的 Token 消耗
type Usage struct {
	PromptTokens int `json:"prompt_tokens"` // 输入 Token，含命中缓存的部分
	// CachedTokens 是 PromptTokens 中命中缓存的数量。接口未返回该字段时为 0
	CachedTokens     int `json:"cached_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens"` // 产生的 Token 数量
}

// 工具定义，让模型理解工具的用途
type ToolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"input_schema"`
}

// 模型发起工具调用
type ToolCall struct {
	ID   string `json:"id"`   // 此次请求的 ID
	Name string `json:"name"` // 调用的工具名
	// 传递的参数
	Arguments json.RawMessage `json:"arguments"`
}

// 工具执行完毕返回的结果
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Output     string `json:"output"`   // 例如控制台输出或报错
	IsError    bool   `json:"is_error"` // 是否失败
	// 失败时的领域错误码
	ErrorCode ErrorCode `json:"error_code,omitempty"`
}
