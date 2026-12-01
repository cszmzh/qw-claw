package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/schema"
	"os"
	"strings"
)

type EditFileTool struct{}

func NewEditFileTool() *EditFileTool {
	return &EditFileTool{}
}

func (t *EditFileTool) Name() string {
	return "edit_file"
}

func (t *EditFileTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name:        t.Name(),
		Description: "对文件进行局部字符串替换。比重写整个文件更安全、快速。请提供足够的 old_text 上下文以确保匹配精准。",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"path": map[string]interface{}{
					"type":        "string",
					"description": "要修改的文件路径。相对路径从工作区算起，也可以使用绝对路径",
				},
				"old_text": map[string]interface{}{
					"type":        "string",
					"description": "文件中原有的文本。必须包含足够的上下文（建议上下各多包含几行）。",
				},
				"new_text": map[string]interface{}{
					"type":        "string",
					"description": "要替换的新文本",
				},
			},
			"required": []string{"path", "old_text", "new_text"},
		},
	}
}

type editFileArgs struct {
	Path    string `json:"path"`
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
}

// fuzzyReplace 四级容错降级替换算法
func fuzzyReplace(originalContent, oldText, newText string) (string, error) {
	// 1. 精确匹配
	count := strings.Count(originalContent, oldText)
	if count == 1 {
		return strings.Replace(originalContent, oldText, newText, 1), nil
	}
	if count > 1 {
		return "", newToolError(schema.ErrEditMultipleMatch, fmt.Sprintf("old_text 匹配到了 %d 处，请提供更多上下文", count), nil)
	}

	// 2. 换行符归一化，将 Windows 系统中的 \r\n 转换为 \n
	normalizedContent := strings.ReplaceAll(originalContent, "\r\n", "\n")
	normalizedOld := strings.ReplaceAll(oldText, "\r\n", "\n")

	count = strings.Count(normalizedContent, normalizedOld)
	if count == 1 {
		return strings.Replace(normalizedContent, normalizedOld, newText, 1), nil
	}

	// 3. Trim Space 匹配，忽略首尾的空行和空格
	trimmedOld := strings.TrimSpace(normalizedOld)
	if trimmedOld != "" {
		count = strings.Count(normalizedContent, trimmedOld)
		if count == 1 {
			// 注意：这里替换时，只能替换被 Trim 后的部分，不能直接用 newText 破坏原缩进
			// TODO：简单实现，如果 newText 没有带有正确缩进，格式可能不美观，待优化
			return strings.Replace(normalizedContent, trimmedOld, newText, 1), nil
		}
	}

	// 4. 逐行缩进匹配
	return lineByLineReplace(normalizedContent, normalizedOld, newText)
}

// lineByLineReplace 将文本按行切割，去除首尾空白后进行滑动窗口匹配
func lineByLineReplace(content, oldText, newText string) (string, error) {
	contentLines := strings.Split(content, "\n")
	oldLines := strings.Split(strings.TrimSpace(oldText), "\n")

	if len(oldLines) == 0 || len(contentLines) < len(oldLines) {
		return "", newToolError(schema.ErrEditNoMatch, "找不到该文本片段", nil)
	}

	// 清理 oldLines 的每行首尾空白
	for i := range oldLines {
		oldLines[i] = strings.TrimSpace(oldLines[i])
	}

	matchCount := 0
	matchStartIndex := -1
	matchEndIndex := -1

	// 滑动窗口在原始文件中寻找匹配块
	for i := 0; i <= len(contentLines)-len(oldLines); i++ {
		isMatch := true
		for j := 0; j < len(oldLines); j++ {
			if strings.TrimSpace(contentLines[i+j]) != oldLines[j] {
				isMatch = false
				break
			}
		}

		if isMatch {
			matchCount++
			matchStartIndex = i
			matchEndIndex = i + len(oldLines)
		}
	}

	if matchCount == 0 {
		return "", newToolError(schema.ErrEditNoMatch, "在文件中未找到 old_text，请先调用 read_file 仔细确认文件内容和缩进", nil)
	}
	if matchCount > 1 {
		return "", newToolError(schema.ErrEditMultipleMatch, fmt.Sprintf("模糊匹配到了 %d 处，请提供更多上下文以精确定位", matchCount), nil)
	}

	// 执行替换：将匹配到的原始行范围替换为 newText 拆分后的行
	var newContentLines []string
	newContentLines = append(newContentLines, contentLines[:matchStartIndex]...)
	newContentLines = append(newContentLines, newText) // 插入新内容
	newContentLines = append(newContentLines, contentLines[matchEndIndex:]...)

	return strings.Join(newContentLines, "\n"), nil
}

func (t *EditFileTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var input editFileArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", newToolError(schema.ErrInvalidArgs, "参数解析失败", err)
	}

	fullPath, err := resolvePath(ctx, input.Path)
	if err != nil {
		return "", err
	}

	// 1. 读取原文件内容
	contentBytes, err := os.ReadFile(fullPath)
	if err != nil {
		return "", fsError("读取文件失败，请确认路径是否正确", err)
	}
	originalContent := string(contentBytes)

	// 2. 调用多级模糊替换算法
	newContent, err := fuzzyReplace(originalContent, input.OldText, input.NewText)
	if err != nil {
		// 将具体的报错原样返回，让模型自行纠正
		// 这里的 err 文案已足够清晰，所以可以直接返回
		// 不要同时返回 output 和 err，这样上层会丢弃掉 output，反馈给模型的信息少了
		return "", err
	}

	// 3. 将新内容安全地写回磁盘
	if err := os.WriteFile(fullPath, []byte(newContent), 0644); err != nil {
		return "", fsError("写入文件失败", err)
	}

	return fmt.Sprintf("成功修改文件: %s", input.Path), nil
}
