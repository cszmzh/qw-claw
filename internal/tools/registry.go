package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/schema"
)

// BaseTool 定义所有工具的通用接口
type BaseTool interface {
	// Name 返回工具的全局唯一名称
	Name() string

	// Definition 给模型提供的工具元信息和参数 JSON schema
	Definition() schema.ToolDefinition

	// Execute 接收模型给的 JSON 参数，执行具体业务逻辑
	Execute(ctx context.Context, args json.RawMessage) (string, error)
}

// MiddlewareFunc 在工具执行前拦截调用；返回 false 时工具不会执行，rejectReason 回传给模型
type MiddlewareFunc func(ctx context.Context, call schema.ToolCall) (allowed bool, rejectReason string)

type Registry interface {
	// Register 挂载新工具
	Register(tool BaseTool)

	// Use 全局挂载 Middleware，对所有工具生效，按挂载顺序执行
	Use(mw MiddlewareFunc)

	// GetAvailableTools 返回当前所有可用的工具 Schema
	GetAvailableTools() []schema.ToolDefinition

	// Execute 执行工具并返回结果
	Execute(ctx context.Context, call schema.ToolCall) schema.ToolResult
}

type registryImpl struct {
	tools       map[string]BaseTool
	middlewares []MiddlewareFunc
}

func NewRegistry() Registry {
	return &registryImpl{
		tools: make(map[string]BaseTool),
	}
}

// Use 需在服务启动前调用，运行期间不支持并发挂载
func (r *registryImpl) Use(mw MiddlewareFunc) {
	r.middlewares = append(r.middlewares, mw)
}

func (r *registryImpl) Register(tool BaseTool) {
	name := tool.Name()
	if _, exists := r.tools[name]; exists {
		log.Printf("[Warning] 工具 '%s' 已经被注册，将被覆盖。\n", name)
	}
	r.tools[name] = tool
	log.Printf("[Registry] 成功挂载工具: %s\n", name)
}

func (r *registryImpl) GetAvailableTools() []schema.ToolDefinition {
	var defs []schema.ToolDefinition
	for _, tool := range r.tools {
		defs = append(defs, tool.Definition())
	}
	return defs
}

func (r *registryImpl) Execute(ctx context.Context, call schema.ToolCall) schema.ToolResult {
	// 耗时包含 Middleware 的审批等待，intercepted 属性用于区分
	ctx, span := observability.StartSpan(ctx, "Tool.Execute")
	defer span.End()
	span.SetAttr("tool_name", call.Name)
	span.SetAttr("arguments", observability.Truncate(string(call.Arguments), 500))

	// 1. 路由查找：如果在注册表中找不到该工具，这是模型产生了幻觉，直接向模型抛出错误
	tool, exists := r.tools[call.Name]
	if !exists {
		errMsg := fmt.Sprintf("Error [%s]: 系统中不存在名为 '%s' 的工具。", schema.ErrToolNotFound, call.Name)
		span.SetAttr("is_error", true)
		span.SetAttr("error_code", schema.ErrToolNotFound)
		return schema.ToolResult{
			ToolCallID: call.ID,
			Output:     errMsg,
			IsError:    true, // 标记为错误，模型看到后会尝试纠正
			ErrorCode:  schema.ErrToolNotFound,
		}
	}

	// 2. 依次运行 Middleware，任一拒绝即不执行工具，以错误形式让模型读到拒绝原因
	for _, mw := range r.middlewares {
		if allowed, reason := mw(ctx, call); !allowed {
			log.Printf("[Registry] 工具 %s 被 Middleware 拦截: %s\n", call.Name, reason)
			span.SetAttr("is_error", true)
			span.SetAttr("intercepted", true)
			span.SetAttr("reject_reason", reason)
			span.SetAttr("error_code", schema.ErrApprovalRejected)
			return schema.ToolResult{
				ToolCallID: call.ID,
				Output:     fmt.Sprintf("Error [%s]: 执行被系统拦截。原因: %s", schema.ErrApprovalRejected, reason),
				IsError:    true,
				ErrorCode:  schema.ErrApprovalRejected,
			}
		}
	}

	// 3. 执行工具逻辑：将原始的 JSON 字节流直接丢给具体工具
	output, err := tool.Execute(ctx, call.Arguments)

	// 4. 封装结果：将执行结果或底层物理错误封装后返回给 Main Loop
	// 错误码同时写入结构化字段（供 Recovery 匹配）和文本（供模型阅读）
	if err != nil {
		code := CodeOf(err)
		errMsg := fmt.Sprintf("Error [%s] executing %s: %v", code, call.Name, err)
		// 记录 Recovery 注入建议之前的原始报错
		span.SetAttr("is_error", true)
		span.SetAttr("error_code", code)
		span.SetError(err)
		return schema.ToolResult{
			ToolCallID: call.ID,
			Output:     errMsg,
			IsError:    true,
			ErrorCode:  code,
		}
	}

	// 只保留输出预览，防止 Trace 文件过度膨胀
	span.SetAttr("output_preview", observability.Truncate(output, 200))
	span.SetAttr("output_len", len(output))

	return schema.ToolResult{
		ToolCallID: call.ID,
		Output:     output,
		IsError:    false,
	}
}
