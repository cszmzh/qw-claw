package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/schema"
	"io"
	"os"
)

// ReadFileTool 读取本地文件内容的工具，工作区由 ctx 在每次执行时传入
type ReadFileTool struct{}

func NewReadFileTool() *ReadFileTool {
	return &ReadFileTool{}
}

func (t *ReadFileTool) Name() string {
	return "read_file"
}

// Definition 描述这个工具的用途和参数格式
func (t *ReadFileTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name:        t.Name(),
		Description: "读取指定路径的文件内容。相对路径从工作区算起，也可以使用绝对路径。",
		// 遵循 JSON Schema 规范定义参数
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"path": map[string]interface{}{
					"type":        "string",
					"description": "要读取的文件路径，如 cmd/claw/main.go",
				},
			},
			"required": []string{"path"},
		},
	}
}

// 反序列化过来，模型发送过来的 path 参数，由上方定义
type readFileArgs struct {
	Path string `json:"path"`
}

func (t *ReadFileTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	// 1. 延迟解析：将大模型传过来的 JSON 参数解析为强类型结构体
	var input readFileArgs
	if err := json.Unmarshal(args, &input); err != nil {
		// 返回 error 会被 Registry 捕获并传给大模型，模型会知道 JSON 写错了
		return "", newToolError(schema.ErrInvalidArgs, "参数解析失败", err)
	}

	// 2. 基于当前会话工作区解析路径
	fullPath, err := resolvePath(ctx, input.Path)
	if err != nil {
		return "", err
	}

	// 3. 执行物理 IO 操作
	file, err := os.Open(fullPath)
	if err != nil {
		return "", fsError("打开文件失败", err)
	}
	defer file.Close()

	content, err := io.ReadAll(file)
	if err != nil {
		return "", fsError("读取文件内容失败", err)
	}

	// 4. 长度截断保护
	// 防止模型读取大文件导致 Context 爆炸 OOM，在工具内部进行物理截断
	const maxLen = 8000
	if len(content) > maxLen {
		truncatedMsg := fmt.Sprintf("%s\n\n...[由于内容过长，已被系统截断至前 %d 字节]...", string(content[:maxLen]), maxLen)
		return truncatedMsg, nil
	}

	return string(content), nil
}
