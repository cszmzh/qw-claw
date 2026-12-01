package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cszmzh/qw-claw/internal/schema"
)

func execTool(t *testing.T, dir string, tool BaseTool, args any) error {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.Execute(WithWorkDir(context.Background(), dir), raw)
	return err
}

func TestToolErrorCodes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dup.txt"), []byte("a\nfoo\nb\nfoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		tool BaseTool
		args any
		want schema.ErrorCode
	}{
		{"read_not_found", NewReadFileTool(), map[string]string{"path": "missing.txt"}, schema.ErrFileNotFound},
		{"read_directory", NewReadFileTool(), map[string]string{"path": "sub"}, schema.ErrIsDirectory},
		{"edit_not_found", NewEditFileTool(), map[string]string{"path": "missing.txt", "old_text": "x", "new_text": "y"}, schema.ErrFileNotFound},
		{"edit_no_match", NewEditFileTool(), map[string]string{"path": "dup.txt", "old_text": "nothing", "new_text": "y"}, schema.ErrEditNoMatch},
		{"edit_multiple_match", NewEditFileTool(), map[string]string{"path": "dup.txt", "old_text": "foo", "new_text": "y"}, schema.ErrEditMultipleMatch},
		{"bash_cmd_not_found", NewBashTool(), map[string]string{"command": "qw_claw_no_such_cmd"}, schema.ErrCmdNotFound},
		{"bash_not_executable", NewBashTool(), map[string]string{"command": "./dup.txt"}, schema.ErrCmdNotExecutable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := execTool(t, dir, c.tool, c.args)
			if got := CodeOf(err); got != c.want {
				t.Fatalf("期望错误码 %s，实际 %s（err=%v）", c.want, got, err)
			}
		})
	}
}

func TestReadPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 用户不受文件权限限制")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(p, []byte("x"), 0000); err != nil {
		t.Fatal(err)
	}
	err := execTool(t, dir, NewReadFileTool(), map[string]string{"path": "secret.txt"})
	if got := CodeOf(err); got != schema.ErrPermissionDenied {
		t.Fatalf("期望 %s，实际 %s（err=%v）", schema.ErrPermissionDenied, got, err)
	}
}

func TestBashNonZeroExitIsNotToolError(t *testing.T) {
	if err := execTool(t, t.TempDir(), NewBashTool(), map[string]string{"command": "exit 1"}); err != nil {
		t.Fatalf("普通非 0 退出码不应作为工具错误: %v", err)
	}
}

func TestCodeOfFallback(t *testing.T) {
	_, err := os.Open(filepath.Join(t.TempDir(), "missing"))
	if got := CodeOf(err); got != schema.ErrFileNotFound {
		t.Fatalf("未包装的 fs 错误应兜底为 %s，实际 %s", schema.ErrFileNotFound, got)
	}
	if got := CodeOf(errors.New("boom")); got != schema.ErrUnknown {
		t.Fatalf("期望 %s，实际 %s", schema.ErrUnknown, got)
	}
}

func TestRegistryExposesErrorCode(t *testing.T) {
	r := NewRegistry()
	r.Register(NewReadFileTool())
	ctx := WithWorkDir(context.Background(), t.TempDir())

	res := r.Execute(ctx, schema.ToolCall{ID: "1", Name: "read_file", Arguments: json.RawMessage(`{"path":"missing.txt"}`)})
	if !res.IsError || res.ErrorCode != schema.ErrFileNotFound || !strings.Contains(res.Output, "[ERR_FILE_NOT_FOUND]") {
		t.Fatalf("read_file 错误码未透出: %+v", res)
	}

	res = r.Execute(ctx, schema.ToolCall{ID: "2", Name: "no_such_tool"})
	if res.ErrorCode != schema.ErrToolNotFound {
		t.Fatalf("期望 %s，实际 %+v", schema.ErrToolNotFound, res)
	}
}
