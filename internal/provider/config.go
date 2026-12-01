package provider

import (
	"fmt"
	"os"
	"strings"
)

// MessageFormat 表示模型使用的消息格式（OpenAI 与 Anthropic 的消息协议不同）
type MessageFormat string

// 支持的消息格式常量
const (
	MessageFormatOpenAI    MessageFormat = "openai"
	MessageFormatAnthropic MessageFormat = "anthropic"
)

// NewProviderFromEnv 根据环境变量构建 LLMProvider。
// 这是主流的“配置文件 + 环境变量覆盖”做法，把 provider 选型交给配置而不是硬编码。
//
// 支持的环境变量：
//   - LLM_MESSAGE_FORMAT：消息格式，可选 openai / anthropic，默认 openai
//   - LLM_MODEL：模型名，未设置时 panic
//   - LLM_BASE_URL：自定义 API 地址，未设置时 panic
//   - API_KEY：API 密钥（两种消息格式共用）
func NewProviderFromEnv() (LLMProvider, error) {
	model := strings.TrimSpace(os.Getenv("LLM_MODEL"))
	if model == "" {
		panic("请设置 LLM_MODEL 环境变量")
	}
	return newProvider(formatFromEnv(), model, strings.TrimSpace(os.Getenv("LLM_BASE_URL")))
}

func formatFromEnv() MessageFormat {
	format := MessageFormat(strings.ToLower(strings.TrimSpace(os.Getenv("LLM_MESSAGE_FORMAT"))))
	if format == "" {
		format = MessageFormatOpenAI
	}
	return format
}

func newProvider(format MessageFormat, model, baseURL string) (LLMProvider, error) {
	switch format {
	case MessageFormatOpenAI:
		return NewOpenAIProvider(model, baseURL), nil
	case MessageFormatAnthropic:
		return NewClaudeProvider(model, baseURL), nil
	default:
		return nil, fmt.Errorf("不支持的 LLM_MESSAGE_FORMAT: %q（可选值：openai、anthropic）", os.Getenv("LLM_MESSAGE_FORMAT"))
	}
}
