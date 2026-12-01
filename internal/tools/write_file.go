package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/schema"
	"os"
	"path/filepath"
)

type WriteFileTool struct{}

func NewWriteFileTool() *WriteFileTool {
	return &WriteFileTool{}
}

func (t *WriteFileTool) Name() string {
	return "write_file"
}

func (t *WriteFileTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name:        t.Name(),
		Description: "创建或覆盖写入一个文件。如果目录不存在会自动创建。相对路径从工作区算起，也可以使用绝对路径。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"path": map[string]interface{}{
					"type":        "string",
					"description": "要写入的文件路径，如 src/main.go",
				},
				"content": map[string]interface{}{
					"type":        "string",
					"description": "要写入的完整文件内容",
				},
			},
			"required": []string{"path", "content"},
		},
	}
}

type writeFileArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (t *WriteFileTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var input writeFileArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", newToolError(schema.ErrInvalidArgs, "参数解析失败", err)
	}

	fullPath, err := resolvePath(ctx, input.Path)
	if err != nil {
		return "", err
	}

	// 自动创建缺失的父级目录
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return "", fsError("创建父目录失败", err)
	}

	// 写入文件内容，权限 0644
	if err := os.WriteFile(fullPath, []byte(input.Content), 0644); err != nil {
		return "", fsError("写入文件失败", err)
	}

	return fmt.Sprintf("成功将内容写入文件: %s", input.Path), nil
}
