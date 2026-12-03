package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cszmzh/qw-claw/internal/schema"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"
	"os"
)

type OpenAIProvider struct {
	client openai.Client
	model  string
}

// NewOpenAIProvider 创建 OpenAI 兼容的 Provider。
// baseURL 由调用方传入，为空时 panic。
func NewOpenAIProvider(model string, baseURL string) *OpenAIProvider {
	apiKey := os.Getenv("API_KEY")
	if apiKey == "" {
		panic("请设置 API_KEY 环境变量")
	}

	if baseURL == "" {
		panic("请设置 LLM_BASE_URL 环境变量")
	}
	return &OpenAIProvider{
		client: openai.NewClient(option.WithAPIKey(apiKey), option.WithBaseURL(baseURL)),
		model:  model,
	}
}

func (p *OpenAIProvider) Generate(ctx context.Context, msgs []schema.Message, availableTools []schema.ToolDefinition) (*schema.Message, error) {
	var openaiMsgs []openai.ChatCompletionMessageParamUnion

	// 1. 翻译上下文消息
	for _, msg := range msgs {
		switch msg.Role {
		case schema.RoleSystem:
			openaiMsgs = append(openaiMsgs, openai.SystemMessage(msg.Content))

		case schema.RoleUser:
			// 需要判断 ToolCallID 是否为空，指定对应某次工具调用
			if msg.ToolCallID != "" {
				openaiMsgs = append(openaiMsgs, openai.ToolMessage(msg.Content, msg.ToolCallID))
			} else if len(msg.Images) > 0 {
				parts := []openai.ChatCompletionContentPartUnionParam{openai.TextContentPart(msg.Content)}
				for _, img := range msg.Images {
					parts = append(parts, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{
						URL: "data:" + img.MIME + ";base64," + img.Data,
					}))
				}
				openaiMsgs = append(openaiMsgs, openai.UserMessage(parts))
			} else {
				openaiMsgs = append(openaiMsgs, openai.UserMessage(msg.Content))
			}

		case schema.RoleAssistant:
			// 模型回复
			astParam := openai.ChatCompletionAssistantMessageParam{}

			if msg.Content != "" {
				astParam.Content = openai.ChatCompletionAssistantMessageParamContentUnion{
					OfString: openai.String(msg.Content),
				}
			}

			// 工具调用
			if len(msg.ToolCalls) > 0 {
				var toolCalls []openai.ChatCompletionMessageToolCallUnionParam
				for _, tc := range msg.ToolCalls {
					toolCalls = append(toolCalls, openai.ChatCompletionMessageToolCallUnionParam{
						// OfFunction 对应 GetFunction()，字段类型严格要求为指针
						OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
							ID:   tc.ID,
							Type: "function",
							Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
								Name:      tc.Name,
								Arguments: string(tc.Arguments),
							},
						},
					})
				}
				astParam.ToolCalls = toolCalls
			}

			openaiMsgs = append(openaiMsgs, openai.ChatCompletionMessageParamUnion{
				OfAssistant: &astParam,
			})
		}
	}

	// 2. 工具定义
	var openaiTools []openai.ChatCompletionToolUnionParam
	for _, toolDef := range availableTools {
		var params shared.FunctionParameters

		// 尝试直接断言，如果不成功则通过 JSON 往返序列化来保证类型匹配
		if m, ok := toolDef.InputSchema.(map[string]interface{}); ok {
			params = shared.FunctionParameters(m)
		} else {
			// fallback：JSON 往返序列化
			b, _ := json.Marshal(toolDef.InputSchema)
			_ = json.Unmarshal(b, &params)
		}

		openaiTools = append(openaiTools, openai.ChatCompletionFunctionTool(
			shared.FunctionDefinitionParam{
				Name:        toolDef.Name,
				Description: openai.String(toolDef.Description),
				Parameters:  params,
			},
		))
	}

	// 3. 构建请求并发送
	params := openai.ChatCompletionNewParams{
		Model:    p.model,
		Messages: openaiMsgs,
	}

	// 仅当存在工具时才携带 Tools 字段，避免无工具时把空切片传入，序列化会变成 "tools": []
	// 这里要注意 nil 切片和空切片的区别
	// var s []int 为 nil 切片，s == nil 为 true
	// s := make([]int, 0) 为空切片，s == nil 为 false
	if len(openaiTools) > 0 {
		params.Tools = openaiTools
	}

	resp, err := p.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("API 请求失败: %w", withResponseBody(err))
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("API 返回了空的 Choices")
	}

	// 4. 将 API Response 反向翻译为内部 schema.Message
	choice := resp.Choices[0].Message
	resultMsg := &schema.Message{
		Role:    schema.RoleAssistant,
		Content: choice.Content,
	}

	// 部分兼容接口不返回 usage，此时保持 nil，交由上层判断
	if resp.Usage.TotalTokens > 0 {
		resultMsg.Usage = &schema.Usage{
			PromptTokens:     int(resp.Usage.PromptTokens),
			CachedTokens:     int(resp.Usage.PromptTokensDetails.CachedTokens),
			CompletionTokens: int(resp.Usage.CompletionTokens),
		}
	}

	for _, tc := range choice.ToolCalls {
		if tc.Type == "function" {
			resultMsg.ToolCalls = append(resultMsg.ToolCalls, schema.ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: []byte(tc.Function.Arguments), // 提取 JSON 字符串字节
			})
		}
	}

	return resultMsg, nil
}

// withResponseBody 把网关返回的错误正文附到错误上。SDK 的 Error() 只保留状态码。
func withResponseBody(err error) error {
	var apiErr *openai.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	body := strings.TrimSpace(apiErr.RawJSON())
	if body == "" {
		body = strings.TrimSpace(string(apiErr.DumpResponse(true)))
	}
	if body == "" {
		return err
	}
	const maxRunes = 2000
	if r := []rune(body); len(r) > maxRunes {
		body = string(r[:maxRunes]) + "..."
	}
	return fmt.Errorf("%w\n响应体: %s", err, body)
}
