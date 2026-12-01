package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/cszmzh/qw-claw/internal/schema"
)

// ReminderInjector 死循环探测器：同一工具以相同参数连续失败达到阈值时，生成一条提醒注入上下文。
// 状态只在一次 Run 内有效，非并发安全，需在主循环 goroutine 中调用。
type ReminderInjector struct {
	threshold int
	// 参数指纹 -> 连续失败次数
	consecutiveFailures map[string]int
}

func NewReminderInjector() *ReminderInjector {
	return &ReminderInjector{
		threshold:           3,
		consecutiveFailures: make(map[string]int),
	}
}

// fingerprint 对工具名 + 规范化后的参数做哈希，规范化后键顺序、空白不同的同一参数视为相同
func fingerprint(call schema.ToolCall) string {
	args := []byte(call.Arguments)
	var v any
	if err := json.Unmarshal(args, &v); err == nil {
		if canonical, err := json.Marshal(v); err == nil {
			args = canonical
		}
	}

	hasher := sha256.New()
	hasher.Write([]byte(call.Name))
	hasher.Write([]byte{0})
	hasher.Write(args)
	return hex.EncodeToString(hasher.Sum(nil))
}

// CheckAndInject 在一轮工具全部执行完后调用，calls 与 results 按下标一一对应。
// 有工具达到阈值时返回一条合并后的提醒消息，否则返回 nil。
func (r *ReminderInjector) CheckAndInject(calls []schema.ToolCall, results []schema.ToolResult) *schema.Message {
	var triggered []string

	for i, call := range calls {
		if i >= len(results) {
			break
		}
		fp := fingerprint(call)

		if !results[i].IsError {
			delete(r.consecutiveFailures, fp)
			continue
		}

		r.consecutiveFailures[fp]++
		failCount := r.consecutiveFailures[fp]
		log.Printf("[Reminder] 工具 %s 执行失败，该参数特征连续失败次数: %d\n", call.Name, failCount)

		if failCount >= r.threshold {
			// 清零后需再次连续失败达到阈值才会重复提醒，避免每轮刷屏
			delete(r.consecutiveFailures, fp)
			triggered = append(triggered, call.Name)
		}
	}

	if len(triggered) == 0 {
		return nil
	}

	log.Printf("[Reminder] ⚠️ 触发死循环干预：%s\n", strings.Join(triggered, "、"))

	return &schema.Message{
		Role: schema.RoleUser,
		Content: fmt.Sprintf(`[SYSTEM REMINDER 警告]
你似乎陷入了死循环。你刚刚连续 %d 次使用相同的参数调用了 '%s' 工具，并且都失败了。
请立即停止这种无效的重试！你的注意力被当前的报错过度吸引了。
你需要：
1. 停止猜测参数，跳出当前的局部思维。
2. 彻底改变你的策略。
3. 如果你确实无法通过现有工具解决当前问题，请直接结束任务并向用户说明你需要什么人工帮助，而不是继续盲目重试。`,
			r.threshold, strings.Join(triggered, "'、'")),
	}
}
