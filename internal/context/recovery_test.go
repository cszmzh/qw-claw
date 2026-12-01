package context

import (
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/schema"
)

func TestRecoveryInject(t *testing.T) {
	rm := NewRecoveryManager()
	raw := "Error [X] executing tool: boom"

	withHint := []schema.ErrorCode{
		schema.ErrFileNotFound,
		schema.ErrPermissionDenied,
		schema.ErrIsDirectory,
		schema.ErrEditNoMatch,
		schema.ErrEditMultipleMatch,
		schema.ErrCmdNotFound,
		schema.ErrCmdNotExecutable,
		schema.ErrCmdTimeout,
		schema.ErrToolNotFound,
		schema.ErrInvalidArgs,
	}
	for _, code := range withHint {
		t.Run(string(code), func(t *testing.T) {
			got := rm.Inject(code, raw)
			if !strings.HasPrefix(got, raw) || !strings.Contains(got, "[系统救援指南]") {
				t.Fatalf("错误码 %s 未注入救援指南: %q", code, got)
			}
		})
	}

	passthrough := []schema.ErrorCode{schema.ErrUnknown, schema.ErrMCPCallFailed, ""}
	for _, code := range passthrough {
		t.Run("passthrough_"+string(code), func(t *testing.T) {
			if got := rm.Inject(code, raw); got != raw {
				t.Fatalf("错误码 %q 应原样返回，实际: %q", code, got)
			}
		})
	}
}
