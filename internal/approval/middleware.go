package approval

import (
	"context"

	"github.com/cszmzh/qw-claw/internal/schema"
)

// Middleware 返回可挂载到 tools.Registry 的拦截器：高危调用挂起等待人工审批，其余直接放行
func Middleware(m *Manager) func(ctx context.Context, call schema.ToolCall) (bool, string) {
	return func(ctx context.Context, call schema.ToolCall) (bool, string) {
		if !IsDangerous(call) {
			return true, ""
		}
		r := m.Wait(ctx, Request{
			SessionID: SessionFrom(ctx),
			ToolName:  call.Name,
			Args:      string(call.Arguments),
		})
		return r.Allowed, r.Reason
	}
}
