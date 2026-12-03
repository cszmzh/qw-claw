package engine

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"

	ctxpkg "github.com/cszmzh/qw-claw/internal/context"
	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/provider"
	"github.com/cszmzh/qw-claw/internal/schema"
	"github.com/cszmzh/qw-claw/internal/tools"
)

type llmKey struct{}
type reporterKey struct{}
type modelNameKey struct{}
type maxTurnsKey struct{}

// WithMaxTurns 限制本次 Run 的最大轮数，超出时 Run 返回错误；n <= 0 或未设置时不限制
func WithMaxTurns(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, maxTurnsKey{}, n)
}

// AgentEngine 引擎。工作区跟随 Session，由调用方在创建会话时指定。
// 模型与模式（慢思考 / 计划模式）跟随 Session 的 Settings，可在聊天中切换。
type AgentEngine struct {
	providers *provider.Pool
	registry  tools.Registry
	// 上下文压缩器。接近提示词预算时摘要更早的历史，并截断超长工具结果
	compactor *ctxpkg.Compactor
	// 工具出错时按错误码注入恢复建议
	recovery *ctxpkg.RecoveryManager
}

func NewAgentEngine(pool *provider.Pool, r tools.Registry) *AgentEngine {
	return &AgentEngine{
		providers: pool,
		registry:  r,
		compactor: ctxpkg.NewCompactor(),
		recovery:  ctxpkg.NewRecoveryManager(),
	}
}

// Run 启动 Agent 生命周期，输出至 Reporter
// prompt 和 images 会作为本轮用户消息写入 session；同一次 Run 内的工具闭环完整保留在内存上下文中
func (e *AgentEngine) Run(ctx context.Context, session *Session, prompt string, images []schema.Image, reporter Reporter) error {
	session.runMu.Lock()
	defer session.runMu.Unlock()

	// 工具在执行时从 ctx 读取工作区，同一份 Registry 才能服务不同目录的会话
	ctx = tools.WithWorkDir(ctx, session.WorkDir)
	// 共享的 CostTracker 从 ctx 找到本会话记账；RunSub 沿用此 ctx，子智能体的花费也计入本会话
	ctx = observability.WithRecorder(ctx, session)

	// 每次 Run 读取一次会话配置，Run 期间切换的配置从下一次 Run 生效
	settings := session.Settings()
	llm, ok := e.providers.Get(settings.Model)
	if !ok {
		settings.Model = e.providers.Default()
		llm, _ = e.providers.Get(settings.Model)
	}
	mode := settings.Mode.Info()

	// spawn_subagent 经由 Registry 回调 RunSub 时，从 ctx 取回本次 Run 的模型与 Reporter
	ctx = context.WithValue(ctx, llmKey{}, llm)
	ctx = context.WithValue(ctx, reporterKey{}, reporter)
	ctx = context.WithValue(ctx, modelNameKey{}, settings.Model)

	// 根 Span 覆盖本次 Run 的完整生命周期，无论成功失败都在退出时导出 Trace
	turnCount := 0
	ctx, rootSpan := observability.StartSpan(ctx, "Agent.Run")
	rootSpan.SetAttr("session_id", session.ID)
	rootSpan.SetAttr("workdir", session.WorkDir)
	rootSpan.SetAttr("model", settings.Model)
	rootSpan.SetAttr("mode", string(mode.Mode))
	if prompt != "" {
		rootSpan.SetAttr("user_prompt", observability.Truncate(prompt, observability.MaxConversationRunes))
	}
	if len(images) > 0 {
		rootSpan.SetAttr("image_count", len(images))
	}
	defer func() {
		rootSpan.SetAttr("turn_count", turnCount)
		rootSpan.End()
		path, err := observability.ExportToFile(rootSpan, session.WorkDir, session.ID)
		if err != nil {
			log.Printf("[Tracing] 导出 Trace 失败: %v\n", err)
			return
		}
		log.Printf("[Tracing] 本次任务的执行链路已保存至 %s\n", path)
	}()

	log.Printf("[Engine] 唤醒会话 [%s]，锁定工作区: %s\n", session.ID, session.WorkDir)
	log.Printf("[Engine] 模型：%s，模式：%s\n", settings.Model, mode.Mode)
	log.Printf("[Engine] 慢思考模式开关：%v\n", mode.Thinking)
	log.Printf("[Engine] 计划模式开关：%v\n", mode.Plan)

	session.Append(schema.Message{
		Role:    schema.RoleUser,
		Content: prompt,
		Images:  images,
	})

	// 根据当前 Session 工作区，动态组装最新的 System Prompt（每次运行重建，不写入历史）
	composer := ctxpkg.NewPromptComposer(session.WorkDir, mode.Plan)

	// 【核心思路】不再只取最近 6 条。上次摘要之后的历史整段带上，快满时由 Compact 再压成一条摘要。
	contextHistory := []schema.Message{composer.Build()}
	contextHistory = append(contextHistory, session.History()...)

	// 死循环探测器按 Run 创建：多个会话会并发执行 Run，共享实例会导致计数串扰与 map 并发写
	injector := NewReminderInjector()
	maxTurns, _ := ctx.Value(maxTurnsKey{}).(int)

	// 1. 循环
	for {
		if maxTurns > 0 && turnCount >= maxTurns {
			err := fmt.Errorf("超过最大轮数 %d，任务被强制终止", maxTurns)
			rootSpan.SetError(err)
			return err
		}
		turnCount += 1
		log.Printf("[Engine] 会话 %s 第 %d 轮\n", session.ID, turnCount)
		// 循环体内不能用 defer 结束 Turn Span（会拖到 Run 返回才执行），每个出口都需显式 End
		turnCtx, turnSpan := observability.StartSpan(ctx, fmt.Sprintf("Turn-%d", turnCount))

		// 获取工具定义
		availableTools := e.registry.GetAvailableTools()

		// ====== 第一阶段：慢思考，取消工具进行强制思考 ======
		// 仅在首轮规划：后续轮次若每轮都追加计划与执行指令，模型会被持续驱动调用工具而无法结束循环。
		// 规划结果写入 Session；规划指令和执行指令只存在于本次请求。
		if mode.Thinking && turnCount == 1 {
			if reporter != nil {
				// 开始慢思考
				reporter.OnThinking(ctx)
			}

			// 不传工具时模型可能认定自己没有工具而直接给出最终答案，或把工具调用语法写进正文，
			// 因此仅在本次请求中追加规划指令，不写入上下文
			toolNames := make([]string, 0, len(availableTools))
			for _, t := range availableTools {
				toolNames = append(toolNames, t.Name)
			}
			// 上下文压缩检测
			fitted, err := e.compactor.Compact(turnCtx, llm, settings.Model, contextHistory, session.Replace)
			if err != nil {
				turnSpan.SetError(err)
				turnSpan.End()
				return err
			}
			contextHistory = fitted
			planReq := append(append([]schema.Message{}, contextHistory...), schema.Message{
				Role: schema.RoleUser,
				Content: fmt.Sprintf("【规划阶段】本步骤暂不开放工具调用，但 %s 会在下一步提供给你。"+
					"请只用中文简要列出接下来的执行计划（要用哪些工具、按什么顺序），不要输出最终答案，也不要输出任何工具调用语法。",
					strings.Join(toolNames, "、")),
			})

			thinkCtx, thinkSpan := observability.StartSpan(turnCtx, "LLM.Thinking")
			thinkResponse, err := llm.Generate(thinkCtx, planReq, nil)
			recordConversation(thinkSpan, thinkResponse)
			thinkSpan.End()
			if err != nil {
				turnSpan.SetError(err)
				turnSpan.End()
				return fmt.Errorf("慢思考失败，请检查模型调用：%w", err)
			}

			// 追加思考结果到上下文，并以 user 指令收尾，避免模型把思考结果当成已完成的回答
			if thinkResponse.Content != "" {
				log.Printf("[Engine] 会话 %s 思考结果: %s\n", session.ID, observability.Truncate(thinkResponse.Content, 200))
				// 将思考过程持久化到 Session 中
				session.Append(*thinkResponse)
				// 把它追加到当前这一轮的临时上下文中，供 Action 阶段使用
				contextHistory = append(contextHistory,
					*thinkResponse,
					schema.Message{
						Role:    schema.RoleUser,
						Content: "现在请按照上述计划执行。计划中需要查证或操作时，调用对应工具；不需要工具就能完成的部分，直接用文字完成。全部完成后用文字总结结果，不要再调用工具。",
					},
				)
			}
		}

		// ====== 第二阶段，带工具的请求 ======
		// 上下文压缩检测
		fitted, err := e.compactor.Compact(turnCtx, llm, settings.Model, contextHistory, session.Replace)
		if err != nil {
			turnSpan.SetError(err)
			turnSpan.End()
			return err
		}
		contextHistory = fitted
		turnSpan.SetAttr("context_message_count", len(contextHistory))

		actCtx, actSpan := observability.StartSpan(turnCtx, "LLM.Action")
		responseMsg, err := llm.Generate(actCtx, contextHistory, availableTools)
		recordConversation(actSpan, responseMsg)
		if err != nil {
			actSpan.End()
			turnSpan.SetError(err)
			turnSpan.End()
			return fmt.Errorf("模型请求失败：%w", err)
		}
		actSpan.SetAttr("tool_call_count", len(responseMsg.ToolCalls))
		actSpan.End()

		// 响应追加到上下文
		session.Append(*responseMsg)
		contextHistory = append(contextHistory, *responseMsg)

		// 模型回复可能很长，日志只保留开头一段；完整内容仍发给 Reporter
		if responseMsg.Content != "" {
			log.Printf("[Engine] 会话 %s 回复: %s\n", session.ID, observability.Truncate(responseMsg.Content, 200))
		}
		if responseMsg.Content != "" && reporter != nil {
			reporter.OnMessage(ctx, responseMsg.Content)
		}

		// 3. 结束循环判断，如果没有工具调用则跳出
		if len(responseMsg.ToolCalls) == 0 {
			if responseMsg.Content != "" {
				rootSpan.SetAttr("reply", observability.Truncate(responseMsg.Content, observability.MaxConversationRunes))
			}
			log.Println("[Engine] 已完成任务，退出循环")
			turnSpan.End()
			break
		}

		// 4. 行动（Action）与观察（Observation）
		// 传入 turnCtx，并发工具的 Span 平行挂在当前 Turn 下
		log.Printf("[Engine] 🔧 模型请求调用 %d 个工具...", len(responseMsg.ToolCalls))
		observationMsgs, toolResults := e.execTools(turnCtx, e.registry, responseMsg.ToolCalls, reporter, "")
		log.Println("[Engine] 所有并发工具执行完毕，开始聚合观察结果 (Observation)...")

		// 【核心思路】进入下一轮前做死循环探测，提醒紧跟工具结果，同时写入 Session 与本次 Run 的上下文
		if reminder := injector.CheckAndInject(responseMsg.ToolCalls, toolResults); reminder != nil {
			observationMsgs = append(observationMsgs, *reminder)
		}

		// 将所有的工具执行结果（Observation）持久化到 Session 中，开启下一轮的复盘与推理
		session.Append(observationMsgs...)
		contextHistory = append(contextHistory, observationMsgs...)
		turnSpan.End()

		// 循环回到开头，模型将带着这一批新的 Observation 继续下一轮思考
	}
	return nil
}

// 编译时类型检查：确保引擎能被 spawn_subagent 工具拉起
var _ tools.AgentRunner = (*AgentEngine)(nil)

// 追加在工作区系统提示之后。工作区守则与技能对子智能体同样生效，这里只补充执行者的职责。
// 【核心思路】子智能体容易不调用工具、直接编造结论，必须强制它先查证、改完验证再汇报
const subagentDuty = `
# 子智能体职责 (Worker Subagent)
你是主助手派出的执行者，只负责主助手交给你的这一个问题，从排查一直做到修复、验证和汇报。
其他问题可能正由别的子智能体同时处理。

【核心纪律】
1. 只处理派给你的那一题，不碰任务范围以外的文件、服务和进程。
2. 先用工具查证再动手，绝对不允许凭空捏造或猜测！
3. 做过修改或执行过修复命令后，必须再用命令验证结果确实生效。
4. 完成后停止调用工具，用一段纯文本汇报：根因、做过的改动或命令、验证结果、仍未解决的问题。没有把握的地方如实说明，不要编造结果。`

// 子智能体最多跑的轮次，防止它自己卡死
const maxSubTurns = 20

// RunSub 是专为 Subagent 拉起的一次性受限循环：不读写任何 Session，打完就跑。
// 它在主 Run 持有 runMu 期间被工具同步调用，因此不能再加会话锁。
// 模型与 Reporter 取自主 Run 注入的 ctx，工具只能使用传入的受限 registry
func (e *AgentEngine) RunSub(ctx context.Context, taskPrompt string, registry tools.Registry) (string, error) {
	llm, ok := ctx.Value(llmKey{}).(provider.LLMProvider)
	if !ok {
		llm, ok = e.providers.Get(e.providers.Default())
		if !ok {
			return "", fmt.Errorf("子智能体没有可用的模型")
		}
	}
	reporter, _ := ctx.Value(reporterKey{}).(Reporter)

	// 与主循环读同一个工作区的 AGENTS.md 与技能；子智能体不做计划模式
	systemPrompt := subagentDuty
	if dir, err := tools.WorkDirFrom(ctx); err == nil {
		systemPrompt = ctxpkg.NewPromptComposer(dir, false).Build().Content + subagentDuty + "\n\n当前工作区: " + dir
	}
	contextHistory := []schema.Message{
		{Role: schema.RoleSystem, Content: systemPrompt},
		{Role: schema.RoleUser, Content: taskPrompt},
	}

	injector := NewReminderInjector()
	// 【核心思路】子智能体只能使用调用方传入的工具表，其中没有 spawn_subagent，无法再派生
	availableTools := registry.GetAvailableTools()

	for turn := 1; turn <= maxSubTurns; turn++ {
		log.Printf("====== [Subagent Turn %d] ======\n", turn)
		// ctx 中的父 Span 是 spawn_subagent 的 Tool.Execute，子智能体链路自然挂在其下
		turnCtx, turnSpan := observability.StartSpan(ctx, fmt.Sprintf("Subagent.Turn-%d", turn))

		model, _ := ctx.Value(modelNameKey{}).(string)
		if model == "" {
			model = e.providers.Default()
		}
		fitted, err := e.compactor.Compact(turnCtx, llm, model, contextHistory, nil)
		if err != nil {
			turnSpan.SetError(err)
			turnSpan.End()
			return "", err
		}
		contextHistory = fitted
		turnSpan.SetAttr("context_message_count", len(contextHistory))
		actCtx, actSpan := observability.StartSpan(turnCtx, "LLM.Action")
		responseMsg, err := llm.Generate(actCtx, contextHistory, availableTools)
		recordConversation(actSpan, responseMsg)
		if err != nil {
			actSpan.End()
			turnSpan.SetError(err)
			turnSpan.End()
			return "", fmt.Errorf("子智能体推理失败: %w", err)
		}
		actSpan.SetAttr("tool_call_count", len(responseMsg.ToolCalls))
		actSpan.End()
		contextHistory = append(contextHistory, *responseMsg)
		if responseMsg.Content != "" {
			log.Printf("[Engine] 子智能体回复: %s\n", observability.Truncate(responseMsg.Content, 200))
		}

		// 【核心思路】子智能体一旦不再调用工具，就把这段纯文本作为最终汇报返回
		if len(responseMsg.ToolCalls) == 0 {
			turnSpan.End()
			return responseMsg.Content, nil
		}

		observationMsgs, toolResults := e.execTools(turnCtx, registry, responseMsg.ToolCalls, reporter, "[Subagent] ")
		// 【核心思路】子循环同样在进入下一轮前做死循环探测，避免受限工具连续失败后空转
		if reminder := injector.CheckAndInject(responseMsg.ToolCalls, toolResults); reminder != nil {
			observationMsgs = append(observationMsgs, *reminder)
		}
		contextHistory = append(contextHistory, observationMsgs...)
		turnSpan.End()
	}

	return "", fmt.Errorf("子智能体超过 %d 轮仍未完成，已被强制召回，请给它范围更小、更明确的指令", maxSubTurns)
}

// recordConversation 把模型本轮正文写入 Span。空回复不写，避免链路里出现空白 content。
func recordConversation(span *observability.Span, msg *schema.Message) {
	if msg == nil || msg.Content == "" {
		return
	}
	span.SetAttr("content", observability.Truncate(msg.Content, observability.MaxConversationRunes))
}

// execTools 并发执行一批工具调用，返回按调用顺序排列的观察消息与原始结果。
// 【核心思路】namePrefix 只出现在 Reporter 上，让用户看到子智能体正在调用哪个工具
func (e *AgentEngine) execTools(ctx context.Context, registry tools.Registry, calls []schema.ToolCall, reporter Reporter, namePrefix string) ([]schema.Message, []schema.ToolResult) {
	// 先不考虑同时写一个文件
	// 【并行 1】预分配一个固定长度的切片，用于安全地存放各个并发工具的执行结果（Observation）
	// 长度与 ToolCalls 的数量一致
	observationMsgs := make([]schema.Message, len(calls))
	// 原始执行结果，供 Reminder 在本轮结束时分析
	toolResults := make([]schema.ToolResult, len(calls))

	// 【并行 2】声明 WaitGroup 用于阻塞等待所有协程完成
	var wg sync.WaitGroup

	// 【并行 3】遍历模型请求的所有工具，为每一个工具单独 Fork 出一个 Goroutine
	for i, toolCall := range calls {
		wg.Add(1) // 增加计数器

		// 开启协程。注意：一定要将索引 i 和 toolCall 作为参数传入匿名函数，防止闭包变量捕获陷阱
		go func(idx int, call schema.ToolCall) {
			defer wg.Done() // 协程结束时计数器减一

			if reporter != nil {
				// 报告即将在底层执行的工具
				reporter.OnToolCall(ctx, namePrefix+call.Name, string(call.Arguments))
			}

			// 调用底层 Registry 执行工具
			result := registry.Execute(ctx, call)

			if reporter != nil {
				// 先把截断后的原始输出交给 Reporter，救援指南只进入模型上下文
				reporter.OnToolResult(ctx, namePrefix+call.Name, observability.Truncate(result.Output, 200), result.IsError)
			}

			// 拦截工具错误，注入恢复建议后再进入上下文
			if result.IsError {
				result.Output = e.recovery.Inject(result.ErrorCode, result.Output)
				log.Printf("[Recovery] %s%s -> %s\n", namePrefix, call.Name, result.ErrorCode)
			}

			// 【线程安全】由于每个 Goroutine 操作的是预分配切片的不同索引，这里不需要加锁 (Mutex)
			observationMsgs[idx] = schema.Message{
				Role:       schema.RoleUser,
				Content:    result.Output,
				ToolCallID: call.ID,
			}
			toolResults[idx] = result
		}(i, toolCall) // 闭包传参
	}

	// 【并行 4】Join 阻塞等待：挂起直到所有的并发协程全部执行完毕
	wg.Wait()
	return observationMsgs, toolResults
}
