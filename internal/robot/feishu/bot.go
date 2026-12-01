package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/command"
	"github.com/cszmzh/qw-claw/internal/engine"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"log"
	"os"
	"strings"
)

// FeishuBot 封装飞书机器人的配置与核心业务流
type FeishuBot struct {
	client    *lark.Client
	appID     string
	appSecret string
	engine    *engine.AgentEngine // 持有核心引擎引用
	commands  *command.Router     // 聊天指令路由
	workDir   string              // 新建会话绑定的工作区
}

func NewFeishuBot(eng *engine.AgentEngine, cmds *command.Router, workDir string) *FeishuBot {
	appID := os.Getenv("FEISHU_APP_ID")
	appSecret := os.Getenv("FEISHU_APP_SECRET")

	if appID == "" || appSecret == "" {
		log.Fatal("请设置 FEISHU_APP_ID 和 FEISHU_APP_SECRET")
	}

	// 实例化飞书官方客户端
	client := lark.NewClient(appID, appSecret)

	return &FeishuBot{
		client:    client,
		appID:     appID,
		appSecret: appSecret,
		engine:    eng,
		commands:  cmds,
		workDir:   workDir,
	}
}

// GetEventDispatcher 用于注册到 HTTP 服务器，处理来自飞书的 POST 事件
func (b *FeishuBot) GetEventDispatcher() *dispatcher.EventDispatcher {
	encryptKey := os.Getenv("FEISHU_ENCRYPT_KEY")
	verifyToken := os.Getenv("FEISHU_VERIFY_TOKEN")

	// 使用官方 SDK 构建调度器，监听 "接收消息" 事件
	handler := dispatcher.NewEventDispatcher(verifyToken, encryptKey).
		OnP2MessageReceiveV1(func(ctx context.Context, event *larkim.P2MessageReceiveV1) error {
			// 由于飞书消息体是 JSON，我们需要粗略地提取其中的文本内容
			// 这里简单处理：去掉开头结尾的特殊转义字符和引用的机器人名字
			contentStr := *event.Event.Message.Content
			contentStr = strings.TrimPrefix(contentStr, `{"text":"`)
			contentStr = strings.TrimSuffix(contentStr, `"}`)

			chatId := *event.Event.Message.ChatId
			log.Printf("[Feishu] 收到会话 %s 消息: %s\n", chatId, contentStr)

			// 聊天指令在本地即时处理；飞书暂不支持卡片回调，选项以文本列表返回
			if reply, ok := b.commands.Dispatch("feishu:"+chatId, b.workDir, contentStr); ok {
				go (&FeishuReporter{client: b.client, chatId: chatId}).sendMsg(reply.PlainText())
				return nil
			}

			// 注意：收到消息后，不能阻塞 HTTP 回调
			// 我们要为每个请求开启一个独立的 Goroutine 跑 Agent 任务
			go b.handleAgentRun(chatId, contentStr)

			return nil
		}).
		OnP2MessageReadV1(func(ctx context.Context, event *larkim.P2MessageReadV1) error {
			// 消息已读事件，静默忽略（避免日志干扰）
			return nil
		})

	return handler
}

// handleAgentRun 是连接飞书与底层引擎的桥梁
func (b *FeishuBot) handleAgentRun(chatId string, prompt string) {
	// 为当前聊天窗口实例化一个专属的 Reporter
	reporter := &FeishuReporter{
		client: b.client,
		chatId: chatId,
	}

	sessionID := "feishu:" + chatId
	session := engine.GlobalSessionMgr.GetOrCreate(sessionID, b.workDir)
	// 高危操作的审批请求发回当前会话，审批口令也只接受来自当前会话的回复
	ctx := approval.WithPrompter(approval.WithSession(context.Background(), sessionID), reporter)
	// 启动引擎
	err := b.engine.Run(ctx, session, prompt, reporter)
	if err != nil {
		reporter.sendMsg(fmt.Sprintf("❌ Agent 运行崩溃: %v", err))
	}
}

// FeishuReporter 将引擎的输出格式化后发给飞书
type FeishuReporter struct {
	client *lark.Client
	chatId string
}

// sendMsg 封装了调用飞书 OpenAPI 发送卡片 / 文本的操作
func (r *FeishuReporter) sendMsg(text string) {
	// 构建文本消息内容
	textContent := map[string]string{
		"text": text,
	}
	contentBytes, _ := json.Marshal(textContent)
	contentStr := string(contentBytes)

	msgReq := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(larkim.CreateMessageV1ReceiveIDTypeChatId).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(r.chatId).
			MsgType(larkim.MsgTypeText).
			Content(contentStr).
			Build()).
		Build()

	_, _ = r.client.Im.Message.Create(context.Background(), msgReq)
}

func (r *FeishuReporter) OnThinking(ctx context.Context) {
	// 仅发一个轻量级提示，避免飞书刷屏
	r.sendMsg("🤔 模型正在慢思考 (Thinking)...")
}

func (r *FeishuReporter) OnToolCall(ctx context.Context, toolName string, args string) {
	r.sendMsg(fmt.Sprintf("🛠️ **正在执行工具**：`%s`\n参数：`%s`", toolName, args))
}

func (r *FeishuReporter) OnToolResult(ctx context.Context, toolName string, result string, isError bool) {
	if isError {
		r.sendMsg(fmt.Sprintf("⚠️ **执行报错** (%s)：\n%s", toolName, result))
	} else {
		// 成功时仅汇报成功，不刷全量日志
		r.sendMsg(fmt.Sprintf("✅ **执行成功** (%s)", toolName))
	}
}

func (r *FeishuReporter) OnMessage(ctx context.Context, content string) {
	// 将模型最终的纯文本回答发给用户
	r.sendMsg(content)
}

// PromptApproval 以文本口令的方式请求审批，用户回复的 /approve、/reject 由指令路由处理
func (r *FeishuReporter) PromptApproval(ctx context.Context, req approval.Request) error {
	r.sendMsg(fmt.Sprintf("⚠️ **高危操作审批请求**\nAgent 试图执行以下动作：\n- 工具：%s\n- 参数：%s\n\n任务 ID：%s\n👉 请回复 \"/approve %s\" 放行，或 \"/reject %s\" 拒绝",
		req.ToolName, req.Args, req.ID, req.ID, req.ID))
	return nil
}

// 编译时类型检查：确保 FeishuReporter 实现了 Reporter 与审批接口
var (
	_ engine.Reporter   = (*FeishuReporter)(nil)
	_ approval.Prompter = (*FeishuReporter)(nil)
)
