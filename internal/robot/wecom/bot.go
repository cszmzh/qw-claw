package wecom

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/cszmzh/qw-claw/internal/engine"
	aibot "github.com/go-sphere/wecom-aibot-go-sdk/aibot"
)

// WecomBot 封装企业微信机器人的配置与核心业务流
type WecomBot struct {
	client  *aibot.WSClient
	botID   string
	secret  string
	engine  *engine.AgentEngine // 持有核心引擎引用
	workDir string              // 新建会话绑定的工作区
}

// NewWecomBot 创建企业微信机器人实例
func NewWecomBot(eng *engine.AgentEngine, workDir string) *WecomBot {
	botID := os.Getenv("WECOM_BOT_ID")
	botSecret := os.Getenv("WECOM_BOT_SECRET")

	if botID == "" || botSecret == "" {
		log.Fatal("请设置 WECOM_BOT_ID 和 WECOM_BOT_SECRET")
	}

	// 实例化企业微信官方 WebSocket 客户端
	client := aibot.NewWSClient(aibot.WSClientOptions{
		BotID:  botID,
		Secret: botSecret,
	})

	return &WecomBot{
		client:  client,
		botID:   botID,
		secret:  botSecret,
		engine:  eng,
		workDir: workDir,
	}
}

// Start 建立 WebSocket 长连接并注册消息/事件回调
// 注意：Connect 采用异步拨号，连接结果通过 OnConnected / OnAuthenticated / OnError 回调通知
func (b *WecomBot) Start() {
	// 连接生命周期回调
	b.client.OnConnected(func() {
		log.Println("[Wecom] WebSocket 连接已建立")
	})
	b.client.OnAuthenticated(func() {
		log.Println("[Wecom] 认证成功")
	})
	b.client.OnDisconnected(func(reason string) {
		log.Printf("[Wecom] 连接断开: %s\n", reason)
	})

	// 监听文本消息
	b.client.OnMessageText(func(frame *aibot.WsFrame) {
		var msg aibot.TextMessage
		if err := aibot.ParseMessageBody(frame, &msg); err != nil {
			log.Printf("[Wecom] 解析消息失败: %v\n", err)
			return
		}

		content := msg.Text.Content
		log.Printf("[Wecom] 收到消息 (from=%s, chat=%s): %s\n", msg.From.UserID, msg.ChatID, content)

		// 注意：收到消息后，绝不能阻塞 WebSocket 回调
		// 为每个请求开启一个独立的 Goroutine 跑 Agent 任务
		go b.handleAgentRun(frame, msg.ChatID, msg.From.UserID, content)
	})

	// 发起连接（后台协程异步拨号）
	b.client.Connect()
}

// Disconnect 主动断开 WebSocket 连接，用于程序优雅退出
func (b *WecomBot) Disconnect() {
	b.client.Disconnect()
}

// handleAgentRun 是连接企业微信与底层引擎的桥梁
func (b *WecomBot) handleAgentRun(frame *aibot.WsFrame, chatID, userID, prompt string) {
	// 为当前会话实例化一个专属的 Reporter
	reporter := &WecomReporter{
		client: b.client,
		frame:  frame,
	}

	sessionID := chatID
	if sessionID == "" {
		sessionID = userID
	}
	session := engine.GlobalSessionMgr.GetOrCreate("wecom:"+sessionID, b.workDir)
	// 启动引擎
	err := b.engine.Run(context.Background(), session, prompt, reporter)
	if err != nil {
		reporter.sendMsg(fmt.Sprintf("❌ Agent 运行崩溃: %v", err))
	}
}

// WecomReporter 将引擎的输出通过流式回复发给企业微信
type WecomReporter struct {
	client *aibot.WSClient
	frame  *aibot.WsFrame
}

// sendMsg 封装了调用企业微信流式回复发送文本的操作
func (r *WecomReporter) sendMsg(text string) {
	streamID := aibot.GenerateReqId("stream")
	_, _ = r.client.ReplyStream(r.frame, streamID, text, true, nil, nil)
}

func (r *WecomReporter) OnThinking(ctx context.Context) {
	// 仅发一个轻量级提示，避免刷屏
	r.sendMsg("🤔 模型正在慢思考 (Thinking)...")
}

func (r *WecomReporter) OnToolCall(ctx context.Context, toolName string, args string) {
	r.sendMsg(fmt.Sprintf("🛠️ **正在执行工具**：`%s`\n参数：`%s`", toolName, args))
}

func (r *WecomReporter) OnToolResult(ctx context.Context, toolName string, result string, isError bool) {
	if isError {
		r.sendMsg(fmt.Sprintf("⚠️ **执行报错** (%s)：\n%s", toolName, result))
	} else {
		// 成功时仅汇报成功，不刷全量日志
		r.sendMsg(fmt.Sprintf("✅ **执行成功** (%s)", toolName))
	}
}

func (r *WecomReporter) OnMessage(ctx context.Context, content string) {
	// 将模型最终的纯文本回答发给用户
	r.sendMsg(content)
}

// 编译时类型检查：确保 WecomReporter 实现了 Reporter 接口
var _ engine.Reporter = (*WecomReporter)(nil)
