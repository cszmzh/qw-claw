package wecom

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/command"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/robot/media"
	"github.com/cszmzh/qw-claw/internal/schema"
	aibot "github.com/go-sphere/wecom-aibot-go-sdk/aibot"
)

// 企业微信按钮交互卡片最多支持 6 个按钮，超出时退化为文本列表
const maxCardButtons = 6

// 卡片副标题过长会被截断显示，审批卡片中的工具参数只展示前若干字
const maxCardArgsRunes = 120

// 聊天里的失败原因再短一些，避免把整段 stderr 刷进会话
const maxChatErrorRunes = 80

// 入站消息写日志时只保留开头，避免整段用户原文落盘
const maxLogRunes = 80

// WecomBot 封装企业微信机器人的配置与核心业务流
type WecomBot struct {
	client   *aibot.WSClient
	botID    string
	secret   string
	engine   *engine.AgentEngine // 持有核心引擎引用
	commands *command.Router     // 聊天指令路由
	workDir  string              // 新建会话绑定的工作区
}

// NewWecomBot 创建企业微信机器人实例
func NewWecomBot(eng *engine.AgentEngine, cmds *command.Router, workDir string) *WecomBot {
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
		client:   client,
		botID:    botID,
		secret:   botSecret,
		engine:   eng,
		commands: cmds,
		workDir:  workDir,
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
		log.Printf("[Wecom] 收到消息 (from=%s, chat=%s): %s\n", msg.From.UserID, msg.ChatID, truncateRunes(content, maxLogRunes))

		// 聊天指令在本地即时处理，不进入 Agent 循环
		sessionID := sessionKey(msg.ChatID, msg.From.UserID)
		if reply, ok := b.commands.Dispatch(sessionID, b.workDir, content); ok {
			go b.replyCommand(frame, reply)
			return
		}

		// 注意：收到消息后，绝不能阻塞 WebSocket 回调
		// 为每个请求开启一个独立的 Goroutine 跑 Agent 任务
		go b.handleAgentRun(frame, sessionID, content, nil)
	})

	// 监听图片消息
	b.client.OnMessageImage(func(frame *aibot.WsFrame) {
		var msg aibot.ImageMessage
		if err := aibot.ParseMessageBody(frame, &msg); err != nil {
			log.Printf("[Wecom] 解析图片消息失败: %v\n", err)
			return
		}
		log.Printf("[Wecom] 收到图片消息 (from=%s, chat=%s)\n", msg.From.UserID, msg.ChatID)
		sessionID := sessionKey(msg.ChatID, msg.From.UserID)
		go b.handleImageRun(frame, sessionID, "", []aibot.ImageContent{msg.Image})
	})

	// 监听图文混排消息：文字按顺序拼接，图片单独收集
	b.client.OnMessageMixed(func(frame *aibot.WsFrame) {
		var msg aibot.MixedMessage
		if err := aibot.ParseMessageBody(frame, &msg); err != nil {
			log.Printf("[Wecom] 解析图文消息失败: %v\n", err)
			return
		}
		var texts []string
		var images []aibot.ImageContent
		for _, item := range msg.Mixed.MsgItem {
			switch {
			case item.MsgType == string(aibot.MessageTypeText) && item.Text != nil:
				texts = append(texts, item.Text.Content)
			case item.MsgType == string(aibot.MessageTypeImage) && item.Image != nil:
				images = append(images, *item.Image)
			}
		}
		content := strings.Join(texts, "\n")
		log.Printf("[Wecom] 收到图文消息 (from=%s, chat=%s, images=%d): %s\n", msg.From.UserID, msg.ChatID, len(images), truncateRunes(content, maxLogRunes))
		sessionID := sessionKey(msg.ChatID, msg.From.UserID)
		go b.handleImageRun(frame, sessionID, content, images)
	})

	// 监听卡片按钮点击：按钮 key 即一条完整指令
	b.client.OnEventTemplateCardEvent(b.handleCardEvent)

	// 发起连接（后台协程异步拨号）
	b.client.Connect()
}

// Disconnect 主动断开 WebSocket 连接，用于程序优雅退出
func (b *WecomBot) Disconnect() {
	b.client.Disconnect()
}

// sessionKey 群聊按 chatID、单聊按 userID 隔离会话
func sessionKey(chatID, userID string) string {
	if chatID == "" {
		chatID = userID
	}
	return "wecom:" + chatID
}

// replyCommand 渲染指令结果：有可选项时发按钮卡片，否则发文本
func (b *WecomBot) replyCommand(frame *aibot.WsFrame, reply command.Reply) {
	if len(reply.Options) == 0 || len(reply.Options) > maxCardButtons {
		(&WecomReporter{client: b.client, frame: frame}).sendMsg(reply.PlainText())
		return
	}

	card := aibot.TemplateCard{
		CardType:     string(aibot.TemplateCardTypeButtonInteraction),
		MainTitle:    &aibot.TemplateCardMainTitle{Title: reply.Title},
		SubTitleText: reply.Text,
		TaskID:       aibot.GenerateReqId("task"),
	}
	for _, opt := range reply.Options {
		style := 2
		if opt.Selected {
			style = 1
		}
		card.ButtonList = append(card.ButtonList, aibot.TemplateCardButton{Text: opt.Label, Style: style, Key: opt.Command})
	}
	if _, err := b.client.ReplyTemplateCard(frame, card, nil); err != nil {
		log.Printf("[Wecom] 发送卡片失败: %v\n", err)
	}
}

// parseCardClick 取出按钮 key 与 task_id。
// 长连接回调把它们放在 event.template_card_event 里；SDK 的 TemplateCardEventData 只认顶层 event_key，读出来是空的。
func parseCardClick(raw json.RawMessage) (key, taskID string, err error) {
	var event struct {
		EventKey    string `json:"event_key"`
		EventKeyAlt string `json:"eventkey"`
		TaskID      string `json:"task_id"`
		Nested      *struct {
			EventKey    string `json:"event_key"`
			EventKeyAlt string `json:"eventkey"`
			TaskID      string `json:"task_id"`
		} `json:"template_card_event"`
	}
	if err = json.Unmarshal(raw, &event); err != nil {
		return "", "", err
	}
	key = firstNonEmpty(event.EventKey, event.EventKeyAlt)
	taskID = event.TaskID
	if event.Nested != nil {
		if nestedKey := firstNonEmpty(event.Nested.EventKey, event.Nested.EventKeyAlt); nestedKey != "" {
			key = nestedKey
		}
		if event.Nested.TaskID != "" {
			taskID = event.Nested.TaskID
		}
	}
	return key, taskID, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// handleCardEvent 执行按钮对应的指令，并将原卡片更新为执行结果（需在 5 秒内响应）
func (b *WecomBot) handleCardEvent(frame *aibot.WsFrame) {
	var msg aibot.EventMessage
	if err := aibot.ParseMessageBody(frame, &msg); err != nil {
		log.Printf("[Wecom] 解析卡片事件失败: %v\n", err)
		return
	}
	key, taskID, err := parseCardClick(msg.Event)
	if err != nil {
		log.Printf("[Wecom] 解析卡片事件失败: %v\n", err)
		return
	}
	log.Printf("[Wecom] 卡片点击 (from=%s, chat=%s): %s\n", msg.From.UserID, msg.ChatID, key)
	if key == "" {
		log.Printf("[Wecom] 卡片事件未带按钮 key: %s\n", truncateRunes(string(msg.Event), maxLogRunes))
		return
	}

	reply, ok := b.commands.Dispatch(sessionKey(msg.ChatID, msg.From.UserID), b.workDir, key)
	if !ok {
		return
	}
	title, text := "指令已执行", reply.PlainText()
	if reply.Title != "" && len(reply.Options) == 0 {
		title, text = reply.Title, reply.Text
	}
	card := aibot.TemplateCard{
		CardType:     string(aibot.TemplateCardTypeTextNotice),
		MainTitle:    &aibot.TemplateCardMainTitle{Title: title},
		SubTitleText: text,
		CardAction:   &aibot.TemplateCardAction{Type: 0},
		TaskID:       taskID,
	}
	if _, err := b.client.UpdateTemplateCard(frame, card, nil); err != nil {
		log.Printf("[Wecom] 更新卡片失败，改为发送文本: %v\n", err)
		chatID := msg.ChatID
		if chatID == "" {
			chatID = msg.From.UserID
		}
		_, _ = b.client.SendMarkdown(chatID, text)
	}
}

// handleImageRun 下载并校验图片，全部通过后才进入 Agent 循环
func (b *WecomBot) handleImageRun(frame *aibot.WsFrame, sessionID, prompt string, items []aibot.ImageContent) {
	images, err := b.loadImages(items)
	if err != nil {
		log.Printf("[Wecom] 会话 %s 图片处理失败: %v\n", sessionID, err)
		(&WecomReporter{client: b.client, frame: frame}).sendMsg(fmt.Sprintf("❌ 图片处理失败: %v", err))
		return
	}
	if strings.TrimSpace(prompt) == "" {
		if len(images) == 0 {
			return
		}
		prompt = media.ImageOnlyPrompt
	}
	b.handleAgentRun(frame, sessionID, prompt, images)
}

// loadImages 下载解密每张图片，按内容识别格式并检查数量与大小
func (b *WecomBot) loadImages(items []aibot.ImageContent) ([]schema.Image, error) {
	if len(items) > media.MaxImages {
		return nil, fmt.Errorf("一次最多发送 %d 张图片，本次 %d 张", media.MaxImages, len(items))
	}
	images := make([]schema.Image, 0, len(items))
	mimes := make([]string, 0, len(items))
	for i, item := range items {
		data, _, err := b.client.DownloadFile(item.URL, item.AesKey)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片下载失败: %w", i+1, err)
		}
		img, err := media.NewImage(data)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张%s", i+1, err)
		}
		images = append(images, img)
		mimes = append(mimes, img.MIME)
	}
	if len(images) > 0 {
		log.Printf("[Wecom] 已加载 %d 张图片: %s\n", len(images), strings.Join(mimes, ", "))
	}
	return images, nil
}

// handleAgentRun 是连接企业微信与底层引擎的桥梁
func (b *WecomBot) handleAgentRun(frame *aibot.WsFrame, sessionID, prompt string, images []schema.Image) {
	// 为当前会话实例化一个专属的 Reporter
	reporter := &WecomReporter{
		client: b.client,
		frame:  frame,
	}

	session := engine.GlobalSessionMgr.GetOrCreate(sessionID, b.workDir)
	// 高危操作的审批卡片发回当前会话，按钮点击也只对当前会话生效
	ctx := approval.WithPrompter(approval.WithSession(context.Background(), sessionID), reporter)
	// 启动引擎
	err := b.engine.Run(ctx, session, prompt, images, reporter)
	if err != nil {
		log.Printf("[Wecom] 会话 %s 运行失败: %v\n", sessionID, err)
		reporter.sendMsg(fmt.Sprintf("❌ Agent 运行崩溃: %v", err))
		return
	}
	reporter.flush()
}

// WecomReporter 将引擎的输出通过流式回复发给企业微信。
// 工具调用细节只写日志；聊天里先发第一句说明，结束后再发最终回复。
type WecomReporter struct {
	mu       sync.Mutex
	client   *aibot.WSClient
	frame    *aibot.WsFrame
	hasFirst bool
	latest   string
}

// sendMsg 封装了调用企业微信流式回复发送文本的操作
func (r *WecomReporter) sendMsg(text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	streamID := aibot.GenerateReqId("stream")
	_, err := r.client.ReplyStream(r.frame, streamID, text, true, nil, nil)
	if err != nil {
		log.Printf("[Wecom] 发送消息失败: %v\n", err)
	}
	return err
}

func (r *WecomReporter) OnThinking(ctx context.Context) {
	r.sendMsg("🤔 正在慢思考…")
}

func (r *WecomReporter) OnToolCall(ctx context.Context, toolName string, args string) {
	log.Printf("[Wecom] 调用 %s 参数：%s\n", toolName, truncateRunes(args, maxCardArgsRunes))
}

func (r *WecomReporter) OnToolResult(ctx context.Context, toolName string, result string, isError bool) {
	if isError {
		log.Printf("[Wecom] %s 执行失败：%s\n", toolName, truncateRunes(result, maxChatErrorRunes))
		return
	}
	log.Printf("[Wecom] %s 执行成功\n", toolName)
}

func (r *WecomReporter) OnMessage(ctx context.Context, content string) {
	r.mu.Lock()
	if !r.hasFirst {
		r.hasFirst = true
		r.mu.Unlock()
		r.sendMsg(content)
		return
	}
	r.latest = content
	r.mu.Unlock()
}

// flush 在 Run 成功结束后发送最后一条模型回复。中途的进度说明不进会话。
func (r *WecomReporter) flush() {
	r.mu.Lock()
	latest := r.latest
	r.latest = ""
	r.mu.Unlock()
	if latest != "" {
		r.sendMsg(latest)
	}
}

// PromptApproval 回复带「批准 / 拒绝」按钮的卡片，按钮 key 即审批指令，点击后由 handleCardEvent 处理
func (r *WecomReporter) PromptApproval(ctx context.Context, req approval.Request) error {
	card := aibot.TemplateCard{
		CardType:     string(aibot.TemplateCardTypeButtonInteraction),
		MainTitle:    &aibot.TemplateCardMainTitle{Title: "⚠️ 高危操作审批", Desc: "任务 ID：" + req.ID},
		SubTitleText: fmt.Sprintf("工具：%s\n参数：%s", req.ToolName, truncateRunes(req.Args, maxCardArgsRunes)),
		TaskID:       aibot.GenerateReqId("task"),
		ButtonList: []aibot.TemplateCardButton{
			{Text: "批准", Style: 1, Key: "/approve " + req.ID},
			{Text: "拒绝", Style: 2, Key: "/reject " + req.ID},
		},
	}
	if _, err := r.client.ReplyTemplateCard(r.frame, card, nil); err != nil {
		log.Printf("[Wecom] 发送审批卡片失败，改为发送文本: %v\n", err)
		return r.sendMsg(fmt.Sprintf("⚠️ **高危操作审批请求**\n- 工具：%s\n- 参数：%s\n\n任务 ID：%s\n👉 请回复 \"/approve %s\" 放行，或 \"/reject %s\" 拒绝",
			req.ToolName, req.Args, req.ID, req.ID, req.ID))
	}
	return nil
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

// 编译时类型检查：确保 WecomReporter 实现了 Reporter 与审批接口
var (
	_ engine.Reporter   = (*WecomReporter)(nil)
	_ approval.Prompter = (*WecomReporter)(nil)
)
