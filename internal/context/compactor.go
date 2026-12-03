package context

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
)

const (
	triggerPercent      = 85    // 提示词预算用到这个比例时开始摘要
	keepRecentTokens    = 20000 // 摘要时原样保留的近期 token
	maxToolResultTokens = 4000  // 单条工具结果上限，超出则按 rune 留首尾
	charsPerToken       = 4     // 拉丁文本约 4 个字符 1 个 token；中日韩 1 字 1 token
	tokensPerImage      = 1600  // 单张图片的粗略 token 估算，按主流模型约 1.2MP 图片计
)

const summaryInstruction = `请把以上对话压缩成一份中文历史摘要，供后续轮次继续任务。只写摘要本身，不要调用工具。摘要需要包含：目标、已经做出的决定、做过的事（包括改过的文件或执行过的命令）、尚未完成的事项。没有的部分写「无」。`

// HistoryWriter 在压缩改写了历史时写回会话。子智能体不传。
type HistoryWriter func(msgs []schema.Message)

// Compactor 在请求模型前裁剪上下文：截断超长工具结果，接近窗口时摘要更早的历史。
type Compactor struct{}

func NewCompactor() *Compactor {
	return &Compactor{}
}

// Compact 是压缩入口。未超过提示词预算的 85% 时只截断超长工具结果；超过则再打一次无工具请求生成摘要。
// save 非空且历史被改写时，用去掉系统提示后的消息写回会话。
func (c *Compactor) Compact(ctx context.Context, llm provider.LLMProvider, model string, msgs []schema.Message, save HistoryWriter) ([]schema.Message, error) {
	// 【核心思路】工具结果保留首尾，防止最后一次工具结果超长撑满窗口。
	clipped, changed := clipToolResults(msgs)
	msgs = clipped
	// 【核心思路】触发点用 Input 的 85%，给这次回复和新的工具结果留出余量，不占满整个 Context。
	trigger := provider.PromptBudget(model) * triggerPercent / 100
	if estimateMessages(msgs) < trigger {
		if changed {
			saveHistory(save, msgs)
		}
		return msgs, nil
	}

	// 【核心思路】近期原文原样保留，只摘要更早的历史；切点不能落在工具调用和结果中间，否则下次请求会 400。
	system, head, tail := splitHistory(msgs, keepRecentTokens)
	if len(head) == 0 {
		if changed {
			saveHistory(save, msgs)
		}
		return msgs, nil
	}

	before := estimateMessages(msgs)
	log.Printf("[Compactor] ⚠️ 内存告警：当前上下文长度 (%d token) 超过阈值 (%d)，触发压缩清理...\n", before, trigger)
	// 【核心思路】打码留不下早期决定，所以另打一轮无工具请求，让模型把旧历史写成摘要。
	summary, err := summarize(ctx, llm, head)
	if err != nil {
		return nil, err
	}
	out := make([]schema.Message, 0, len(system)+1+len(tail))
	out = append(out, system...)
	out = append(out, schema.Message{
		Role:    schema.RoleUser,
		Content: "【历史摘要】\n" + summary,
	})
	out = append(out, tail...)
	// 【核心思路】摘要写回会话后，后续轮次只看见「摘要 + 近期原文」，不会把已压缩的历史再送一遍。
	saveHistory(save, out)
	log.Printf("[Compactor] ✅ 压缩完成。上下文长度从 %d 降至 %d token。\n", before, estimateMessages(out))
	return out, nil
}

func summarize(ctx context.Context, llm provider.LLMProvider, head []schema.Message) (string, error) {
	req := make([]schema.Message, 0, len(head)+2)
	req = append(req, schema.Message{
		Role:    schema.RoleSystem,
		Content: "你负责压缩对话历史。只输出摘要，不要调用工具，不要继续执行任务。",
	})
	// 摘要只需要文字，图片换成张数说明，不再重发图片字节
	for _, msg := range head {
		if len(msg.Images) > 0 {
			msg.Content += fmt.Sprintf("（含 %d 张图片）", len(msg.Images))
			msg.Images = nil
		}
		req = append(req, msg)
	}
	req = append(req, schema.Message{Role: schema.RoleUser, Content: summaryInstruction})

	// 【核心思路】不传工具。否则模型会继续执行任务，而不是停下来写摘要。
	resp, err := llm.Generate(ctx, req, nil)
	if err != nil {
		return "", fmt.Errorf("历史摘要失败: %w", err)
	}
	if resp == nil || strings.TrimSpace(resp.Content) == "" {
		return "", fmt.Errorf("历史摘要失败: 模型没有返回摘要")
	}
	return strings.TrimSpace(resp.Content), nil
}

func saveHistory(save HistoryWriter, msgs []schema.Message) {
	if save == nil {
		return
	}
	out := make([]schema.Message, 0, len(msgs))
	for _, msg := range msgs {
		if msg.Role == schema.RoleSystem {
			continue
		}
		out = append(out, msg)
	}
	save(out)
}

func clipToolResults(msgs []schema.Message) ([]schema.Message, bool) {
	out := make([]schema.Message, len(msgs))
	changed := false
	for i, msg := range msgs {
		out[i] = msg
		if msg.Role != schema.RoleUser || msg.ToolCallID == "" {
			continue
		}
		// 【核心思路】按 rune 留首尾，避免按字节切开多字节汉字。
		clipped := clipContent(msg.Content, maxToolResultTokens)
		if clipped != msg.Content {
			out[i].Content = clipped
			changed = true
		}
	}
	return out, changed
}

func clipContent(s string, maxTokens int) string {
	if estimateStringTokens(s) <= maxTokens {
		return s
	}
	runes := []rune(s)
	half := maxTokens / 2
	if half < 1 {
		half = 1
	}
	headEnd := runesForTokens(runes, half, false)
	tailStart := len(runes) - runesForTokens(runes, half, true)
	if tailStart < headEnd {
		tailStart = headEnd
	}
	return string(runes[:headEnd]) + fmt.Sprintf("\n\n...[内容过长，中间 %d 字已截断]...\n\n", tailStart-headEnd) + string(runes[tailStart:])
}

// runesForTokens 返回不超过 maxTokens 的 rune 个数。fromEnd 为真时从末尾数。
func runesForTokens(runes []rune, maxTokens int, fromEnd bool) int {
	units := 0
	step := 1
	i := 0
	if fromEnd {
		step = -1
		i = len(runes) - 1
	}
	for n := 0; n < len(runes); n++ {
		units += unitsOf(runes[i])
		i += step
		if (units+charsPerToken-1)/charsPerToken > maxTokens {
			if n == 0 {
				return 1
			}
			return n
		}
	}
	return len(runes)
}

func splitHistory(msgs []schema.Message, keepTokens int) (system, head, tail []schema.Message) {
	rest := msgs
	if len(msgs) > 0 && msgs[0].Role == schema.RoleSystem {
		system = []schema.Message{msgs[0]}
		rest = msgs[1:]
	}
	if len(rest) == 0 || keepTokens <= 0 {
		return system, nil, append([]schema.Message(nil), rest...)
	}

	tokens := 0
	cut := 0
	fitted := false
	for i := len(rest) - 1; i >= 0; i-- {
		tokens += estimateMessage(rest[i])
		cut = i
		if tokens >= keepTokens {
			fitted = true
			break
		}
	}
	if !fitted {
		cut = 0
	}
	cut = alignToolCut(rest, cut)
	return system, append([]schema.Message(nil), rest[:cut]...), append([]schema.Message(nil), rest[cut:]...)
}

func alignToolCut(msgs []schema.Message, cut int) int {
	if cut <= 0 || cut >= len(msgs) {
		return cut
	}
	if msgs[cut].Role != schema.RoleUser || msgs[cut].ToolCallID == "" {
		return cut
	}
	for i := cut - 1; i >= 0; i-- {
		if msgs[i].Role == schema.RoleAssistant && len(msgs[i].ToolCalls) > 0 {
			return i
		}
	}
	return 0
}

func estimateMessages(msgs []schema.Message) int {
	n := 0
	for _, msg := range msgs {
		n += estimateMessage(msg)
	}
	return n
}

func estimateMessage(msg schema.Message) int {
	n := estimateStringTokens(msg.Content) + len(msg.Images)*tokensPerImage
	for _, tc := range msg.ToolCalls {
		n += estimateStringTokens(tc.Name) + estimateStringTokens(string(tc.Arguments))
	}
	return n
}

func estimateStringTokens(s string) int {
	if s == "" {
		return 0
	}
	units := 0
	for _, r := range s {
		units += unitsOf(r)
	}
	return (units + charsPerToken - 1) / charsPerToken
}

func unitsOf(r rune) int {
	if isCJK(r) {
		return charsPerToken
	}
	return 1
}

func isCJK(r rune) bool {
	switch {
	case r >= 0x2E80 && r <= 0x9FFF:
		return true
	case r >= 0xA000 && r <= 0xA4FF:
		return true
	case r >= 0xAC00 && r <= 0xD7AF:
		return true
	case r >= 0xF900 && r <= 0xFAFF:
		return true
	case r >= 0xFF01 && r <= 0xFF60:
		return true
	case r >= 0xFFE0 && r <= 0xFFE6:
		return true
	case r >= 0x20000 && r <= 0x2FA1F:
		return true
	default:
		return false
	}
}
