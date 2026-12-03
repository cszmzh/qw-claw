package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/schema"
	"os/exec"
	"syscall"
	"time"
)

const (
	defaultBashTimeoutSec = 120
	maxBashTimeoutSec     = 600
)

type BashTool struct{}

func NewBashTool() *BashTool {
	return &BashTool{}
}

func (t *BashTool) Name() string {
	return "bash"
}

func (t *BashTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name:        t.Name(),
		Description: fmt.Sprintf("在工作区执行任意 bash 命令。支持链式命令(如 &&)。返回标准输出(stdout)和标准错误(stderr)。默认 %d 秒超时，编译、测试等耗时命令可用 timeout 参数加长，最多 %d 秒；超时后命令会被终止。", defaultBashTimeoutSec, maxBashTimeoutSec),
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"command": map[string]interface{}{
					"type":        "string",
					"description": "要执行的 bash 命令，例如: ls -la",
				},
				"timeout": map[string]interface{}{
					"type":        "integer",
					"description": fmt.Sprintf("本次命令允许执行的秒数，可选。默认 %d，最大 %d，超过按 %d 执行", defaultBashTimeoutSec, maxBashTimeoutSec, maxBashTimeoutSec),
				},
			},
			"required": []string{"command"},
		},
	}
}

type bashArgs struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// timeoutSec <= 0 时用默认值，超过上限时截到上限
func (a bashArgs) timeoutSec() int {
	switch {
	case a.Timeout <= 0:
		return defaultBashTimeoutSec
	case a.Timeout > maxBashTimeoutSec:
		return maxBashTimeoutSec
	}
	return a.Timeout
}

func (t *BashTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var input bashArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", newToolError(schema.ErrInvalidArgs, "参数解析失败", err)
	}

	workDir, err := workDirFrom(ctx)
	if err != nil {
		return "", err
	}

	// 1. 超时限制，防止模型卡死（例如运行 top 等持续监听的命令）
	timeoutSec := input.timeoutSec()
	timeoutCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	// 在 macOS / Linux 下，将指令包裹在 `bash -c` 中执行，以支持环境变量、管道和逻辑与(&&)等复杂 Shell 语法
	cmd := exec.CommandContext(timeoutCtx, "bash", "-c", input.Command)
	// 超时只杀 bash 时，find / sleep 等子进程会继续占着输出管道，CombinedOutput 一直不返回
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	// 2. 命令的起始目录为当前会话工作区
	cmd.Dir = workDir

	// 执行命令
	out, err := cmd.CombinedOutput()
	outputStr := string(out)

	if errors.Is(timeoutCtx.Err(), context.DeadlineExceeded) {
		limit := fmt.Sprintf("%ds", timeoutSec)
		if input.Timeout > maxBashTimeoutSec {
			limit = fmt.Sprintf("%ds，请求的 %ds 超过上限 %ds", timeoutSec, input.Timeout, maxBashTimeoutSec)
		}
		return "", newToolError(schema.ErrCmdTimeout, fmt.Sprintf("命令执行超时(%s)，已被系统终止\n输出:\n%s", limit, outputStr), nil)
	}

	// 3. 回传错误，Self-Correction 自愈机制
	// 127 / 126 是 shell 约定的“命令不存在 / 不可执行”，作为工具错误交给 Recovery
	// 其它非 0 退出码（如 grep 无匹配返回 1）属于正常结果，拼接成字符串返回，利用大模型的自纠错能力分析
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case 127:
			return "", newToolError(schema.ErrCmdNotFound, fmt.Sprintf("命令不存在\n输出:\n%s", outputStr), err)
		case 126:
			return "", newToolError(schema.ErrCmdNotExecutable, fmt.Sprintf("命令不可执行\n输出:\n%s", outputStr), err)
		}
	}
	if err != nil {
		return fmt.Sprintf("执行报错: %v\n输出:\n%s", err, outputStr), nil
	}

	// 如果没有终端输出（比如仅仅执行了 mkdir），给模型一个明确的执行成功的反馈
	if outputStr == "" {
		return "命令执行成功，无输出。", nil
	}

	// 4. 长度截断保护
	const maxLen = 8000
	if len(outputStr) > maxLen {
		return fmt.Sprintf("%s\n\n...[终端输出过长，已截断至前 %d 字节]...", outputStr[:maxLen], maxLen), nil
	}

	return outputStr, nil
}
