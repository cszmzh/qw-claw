package schema

// ErrorCode 工具层领域错误码，Recovery 按错误码匹配恢复建议，不依赖报错文案
type ErrorCode string

const (
	ErrUnknown           ErrorCode = "ERR_UNKNOWN"
	ErrToolNotFound      ErrorCode = "ERR_TOOL_NOT_FOUND"
	ErrInvalidArgs       ErrorCode = "ERR_INVALID_ARGS"
	ErrFileNotFound      ErrorCode = "ERR_FILE_NOT_FOUND"
	ErrPermissionDenied  ErrorCode = "ERR_PERMISSION_DENIED"
	ErrIsDirectory       ErrorCode = "ERR_IS_DIRECTORY"
	ErrEditNoMatch       ErrorCode = "ERR_EDIT_NO_MATCH"
	ErrEditMultipleMatch ErrorCode = "ERR_EDIT_MULTIPLE_MATCHES"
	ErrCmdNotFound       ErrorCode = "ERR_CMD_NOT_FOUND"      // bash 退出码 127
	ErrCmdNotExecutable  ErrorCode = "ERR_CMD_NOT_EXECUTABLE" // bash 退出码 126
	ErrCmdTimeout        ErrorCode = "ERR_CMD_TIMEOUT"
	ErrMCPCallFailed     ErrorCode = "ERR_MCP_CALL_FAILED"
	ErrApprovalRejected  ErrorCode = "ERR_APPROVAL_REJECTED" // 被 Middleware 拦截或人工审批拒绝
	ErrSubagentFailed    ErrorCode = "ERR_SUBAGENT_FAILED"   // 子智能体推理失败或超过轮次上限
)
