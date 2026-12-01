package engine

import "strings"

// Mode 会话的运行模式，决定是否开启慢思考与计划模式
type Mode string

const (
	ModeFast  Mode = "fast"
	ModeThink Mode = "think"
	ModePlan  Mode = "plan"
)

type ModeInfo struct {
	Mode     Mode
	Desc     string
	Thinking bool // 首轮先慢思考规划
	Plan     bool // 通过 PLAN.md / TODO.md 外部化长程任务状态
}

// Modes 可切换的模式列表，新增模式只需在此追加
var Modes = []ModeInfo{
	{Mode: ModeFast, Desc: "快速执行，不做额外规划"},
	{Mode: ModeThink, Desc: "首轮先慢思考规划，再调用工具执行", Thinking: true},
	{Mode: ModePlan, Desc: "计划模式，通过 PLAN.md / TODO.md 管理长程任务", Plan: true},
}

func ParseMode(s string) (ModeInfo, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, m := range Modes {
		if string(m.Mode) == s {
			return m, true
		}
	}
	return ModeInfo{}, false
}

// Info 返回模式详情，未知模式按 fast 处理
func (m Mode) Info() ModeInfo {
	if info, ok := ParseMode(string(m)); ok {
		return info
	}
	return Modes[0]
}
