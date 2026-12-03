package context

import (
	"fmt"

	"github.com/cszmzh/qw-claw/internal/schema"
)

// RecoveryManager 在工具执行失败时，根据领域错误码注入恢复建议
type RecoveryManager struct{}

func NewRecoveryManager() *RecoveryManager {
	return &RecoveryManager{}
}

// Inject 根据错误码追加恢复建议；没有对应建议的错误码原样返回
func (rm *RecoveryManager) Inject(code schema.ErrorCode, rawError string) string {
	var hint string
	switch code {
	case schema.ErrFileNotFound:
		hint = "路径不正确。请不要凭空猜测，先使用 `bash` 执行 `ls -la` 或 `find . -name` 查找正确的目录结构和文件名。"
	case schema.ErrPermissionDenied:
		hint = "你没有权限操作该路径。请检查工作区限制，或者思考是否应该改为操作其他文件。"
	case schema.ErrIsDirectory:
		hint = "目标路径是一个目录而不是文件。请先使用 `bash` 执行 `ls -la` 列出目录内容，再选择具体的文件。"
	case schema.ErrEditNoMatch:
		hint = "你提供的 old_text 与文件当前内容不一致，或者缺少必要的缩进。请先使用 `read_file` 重新读取该文件，获取最新、准确的内容后再重新编辑。"
	case schema.ErrEditMultipleMatch:
		hint = "你的 old_text 不够具体，命中了多个相同代码块。请在 old_text 中加入上下相邻的几行代码，确保替换的唯一性。"
	case schema.ErrCmdNotFound:
		hint = "系统中未安装该命令。请先思考是否有替代命令，或者是否需要先安装它。"
	case schema.ErrCmdNotExecutable:
		hint = "目标文件没有可执行权限。请使用 `chmod +x` 添加权限，或者通过解释器（如 `bash script.sh`）执行。"
	case schema.ErrCmdTimeout:
		hint = "该命令执行被超时强杀。如果是编译、测试等确实耗时的命令，可以给 `bash` 传更大的 `timeout`（秒，最多 600）后重试；如果它是常驻服务（如 server 或 watch），请将其转入后台执行（例如 `nohup ... &`），不要阻塞主线程。"
	case schema.ErrToolNotFound:
		hint = "你只能调用工具列表中已声明的工具，请检查工具名称拼写，不要编造工具。"
	case schema.ErrInvalidArgs:
		hint = "工具参数不是合法的 JSON 或不符合 input_schema。请对照工具定义检查参数名、类型和必填项后重试。"
	case schema.ErrApprovalRejected:
		hint = "该操作被系统安全策略或人类管理员拒绝。不要原样重试同一命令，请换用更安全的方案，或直接向用户说明情况并询问下一步。"
	case schema.ErrSubagentFailed:
		hint = "子智能体未能完成任务。它可能已经做过部分修改，请先核对现场，再把任务拆成范围更小、目标更明确的指令（如指定文件、服务或进程）后重新派出，或直接自己使用工具完成。"
	default:
		return rawError
	}

	return fmt.Sprintf("%s\n\n[系统救援指南]: %s", rawError, hint)
}
