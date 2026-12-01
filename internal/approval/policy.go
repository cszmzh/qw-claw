package approval

import (
	"encoding/json"
	"regexp"

	"github.com/cszmzh/qw-claw/internal/schema"
)

var dangerousBashPatterns = []*regexp.Regexp{
	regexp.MustCompile(`rm\s+-[a-zA-Z]*r`),
	regexp.MustCompile(`sudo\s+`),
	regexp.MustCompile(`(?i)drop\s+`),
	regexp.MustCompile(`>.*\.go`),
}

// IsDangerous 判断工具调用是否命中高危特征，命中时需要人工审批
func IsDangerous(call schema.ToolCall) bool {
	if call.Name != "bash" {
		return false
	}
	var args struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return false
	}
	for _, p := range dangerousBashPatterns {
		if p.MatchString(args.Command) {
			return true
		}
	}
	return false
}
