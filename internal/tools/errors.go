package tools

import (
	"errors"
	"io/fs"
	"syscall"

	"github.com/cszmzh/qw-claw/internal/schema"
)

// ToolError 带领域错误码的工具错误，Registry 据此填充 ToolResult.ErrorCode
type ToolError struct {
	Code schema.ErrorCode
	Msg  string
	Err  error
}

func newToolError(code schema.ErrorCode, msg string, err error) *ToolError {
	return &ToolError{Code: code, Msg: msg, Err: err}
}

func (e *ToolError) Error() string {
	if e.Err == nil {
		return e.Msg
	}
	return e.Msg + ": " + e.Err.Error()
}

func (e *ToolError) Unwrap() error {
	return e.Err
}

// fsCode 基于 errno 判断文件系统错误，不匹配错误文案
func fsCode(err error) (schema.ErrorCode, bool) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return schema.ErrFileNotFound, true
	case errors.Is(err, fs.ErrPermission):
		return schema.ErrPermissionDenied, true
	case errors.Is(err, syscall.EISDIR):
		return schema.ErrIsDirectory, true
	}
	return "", false
}

// fsError 包装 os 包返回的文件系统错误
func fsError(msg string, err error) *ToolError {
	code, ok := fsCode(err)
	if !ok {
		code = schema.ErrUnknown
	}
	return newToolError(code, msg, err)
}

// CodeOf 提取错误码；未携带错误码的错误按文件系统错误兜底，否则为 ErrUnknown
func CodeOf(err error) schema.ErrorCode {
	var te *ToolError
	if errors.As(err, &te) {
		return te.Code
	}
	if code, ok := fsCode(err); ok {
		return code
	}
	return schema.ErrUnknown
}
