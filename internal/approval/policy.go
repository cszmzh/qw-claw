package approval

import (
	"encoding/json"
	"regexp"

	"github.com/cszmzh/qw-claw/internal/schema"
)

var defaultBashPatterns = []*regexp.Regexp{
	regexp.MustCompile(`rm\s+-[a-zA-Z]*r`),
	regexp.MustCompile(`sudo\s+`),
	regexp.MustCompile(`(?i)drop\s+`),
	regexp.MustCompile(`>.*\.go`),
}

// 生产运维场景额外拦截服务启停与杀进程
var opsBashPatterns = []*regexp.Regexp{
	regexp.MustCompile(`nginx\s+-s`),
	regexp.MustCompile(`systemctl\s+`),
	regexp.MustCompile(`\b(kill|pkill|killall)\s+`),
}

// Policy 高危判定策略：guardedTools 中的工具每次调用都要审批，bash 命令按特征匹配
type Policy struct {
	guardedTools map[string]bool
	bashPatterns []*regexp.Regexp
}

// DefaultPolicy 本地开发场景：只拦截 bash 中的破坏性命令
func DefaultPolicy() *Policy {
	return &Policy{bashPatterns: defaultBashPatterns}
}

// OpsPolicy 生产运维场景：任何文件改写都需审批，并额外拦截服务启停与杀进程
func OpsPolicy() *Policy {
	return &Policy{
		guardedTools: map[string]bool{"write_file": true, "edit_file": true},
		bashPatterns: append(append([]*regexp.Regexp{}, defaultBashPatterns...), opsBashPatterns...),
	}
}

// PolicyByName 按名称取策略：default / ops
func PolicyByName(name string) (*Policy, bool) {
	switch name {
	case "default":
		return DefaultPolicy(), true
	case "ops":
		return OpsPolicy(), true
	}
	return nil, false
}

// IsDangerous 判断工具调用是否命中高危特征，命中时需要人工审批
func (p *Policy) IsDangerous(call schema.ToolCall) bool {
	if p.guardedTools[call.Name] {
		return true
	}
	if call.Name != "bash" {
		return false
	}
	var args struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return false
	}
	for _, re := range p.bashPatterns {
		if re.MatchString(args.Command) {
			return true
		}
	}
	return false
}
