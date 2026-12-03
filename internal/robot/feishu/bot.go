package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"

	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/command"
	"github.com/cszmzh/qw-claw/internal/engine"
	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/robot/media"
	"github.com/cszmzh/qw-claw/internal/schema"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const (
	maxChatArgsRunes  = 120
	maxChatErrorRunes = 80
	maxLogRunes       = 80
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
			msg := event.Event.Message
			if msg == nil || msg.ChatId == nil || msg.Content == nil {
				return nil
			}
			chatID := *msg.ChatId
			msgType := ""
			if msg.MessageType != nil {
				msgType = *msg.MessageType
			}
			// 图片和富文本里的图片要下载，不能堵在 HTTP 回调里
			if msgType == larkim.MsgTypeImage || msgType == larkim.MsgTypePost {
				messageID := ""
				if msg.MessageId != nil {
					messageID = *msg.MessageId
				}
				go b.handleMedia(chatID, messageID, msgType, *msg.Content)
				return nil
			}

			// 飞书消息体是 JSON，文本消息形如 {"text":"..."}，需反序列化才能还原换行与引号
			contentStr := parseText(*msg.Content)
			if contentStr == "" {
				log.Printf("[Feishu] 忽略会话 %s 的非文本消息\n", chatID)
				return nil
			}
			log.Printf("[Feishu] 收到会话 %s 消息: %s\n", chatID, observability.Truncate(contentStr, maxLogRunes))

			// 聊天指令在本地即时处理；飞书暂不支持卡片回调，选项以文本列表返回
			if reply, ok := b.commands.Dispatch("feishu:"+chatID, b.workDir, contentStr); ok {
				go (&FeishuReporter{client: b.client, chatId: chatID}).sendMsg(reply.PlainText())
				return nil
			}

			// 注意：收到消息后，不能阻塞 HTTP 回调
			// 我们要为每个请求开启一个独立的 Goroutine 跑 Agent 任务
			go b.handleAgentRun(chatID, contentStr, nil)

			return nil
		}).
		OnP2MessageReadV1(func(ctx context.Context, event *larkim.P2MessageReadV1) error {
			// 消息已读事件，静默忽略（避免日志干扰）
			return nil
		})

	return handler
}

// parseText 提取文本消息内容；图片等非文本消息没有 text 字段，返回空串
func parseText(content string) string {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		return ""
	}
	return strings.TrimSpace(body.Text)
}

// handleMedia 解析图片或富文本，下载图片后再进入 Agent 循环。富文本里没有图片时按普通文本处理。
func (b *FeishuBot) handleMedia(chatID, messageID, msgType, content string) {
	prompt, keys := parseMedia(msgType, content)
	if len(keys) == 0 {
		if strings.TrimSpace(prompt) == "" {
			log.Printf("[Feishu] 忽略会话 %s 的空消息\n", chatID)
			return
		}
		if reply, ok := b.commands.Dispatch("feishu:"+chatID, b.workDir, prompt); ok {
			(&FeishuReporter{client: b.client, chatId: chatID}).sendMsg(reply.PlainText())
			return
		}
		b.handleAgentRun(chatID, prompt, nil)
		return
	}

	images, err := b.loadImages(context.Background(), messageID, keys)
	if err != nil {
		log.Printf("[Feishu] 会话 %s 图片处理失败: %v\n", chatID, err)
		(&FeishuReporter{client: b.client, chatId: chatID}).sendMsg(fmt.Sprintf("❌ 图片处理失败: %v", err))
		return
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = media.ImageOnlyPrompt
	}
	log.Printf("[Feishu] 收到会话 %s 图文消息 (images=%d): %s\n", chatID, len(images), observability.Truncate(prompt, maxLogRunes))
	b.handleAgentRun(chatID, prompt, images)
}

// loadImages 按 image_key 下载消息里的图片，再做和企微相同的格式与大小校验
func (b *FeishuBot) loadImages(ctx context.Context, messageID string, keys []string) ([]schema.Image, error) {
	if messageID == "" {
		return nil, fmt.Errorf("缺少消息 ID，无法下载图片")
	}
	if len(keys) > media.MaxImages {
		return nil, fmt.Errorf("一次最多发送 %d 张图片，本次 %d 张", media.MaxImages, len(keys))
	}
	images := make([]schema.Image, 0, len(keys))
	mimes := make([]string, 0, len(keys))
	for i, key := range keys {
		req := larkim.NewGetMessageResourceReqBuilder().
			MessageId(messageID).
			FileKey(key).
			Type("image").
			Build()
		resp, err := b.client.Im.MessageResource.Get(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片下载失败: %w", i+1, err)
		}
		if resp.File == nil {
			return nil, fmt.Errorf("第 %d 张图片下载失败: code=%d, msg=%s", i+1, resp.Code, resp.Msg)
		}
		data, err := io.ReadAll(resp.File)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张图片读取失败: %w", i+1, err)
		}
		img, err := media.NewImage(data)
		if err != nil {
			return nil, fmt.Errorf("第 %d 张%s", i+1, err)
		}
		images = append(images, img)
		mimes = append(mimes, img.MIME)
	}
	if len(images) > 0 {
		log.Printf("[Feishu] 已加载 %d 张图片: %s\n", len(images), strings.Join(mimes, ", "))
	}
	return images, nil
}

// parseMedia 从图片或富文本消息里取出文字和 image_key。富文本按段落顺序拼接文字。
func parseMedia(msgType, content string) (string, []string) {
	if msgType == larkim.MsgTypeImage {
		var body struct {
			ImageKey string `json:"image_key"`
		}
		if err := json.Unmarshal([]byte(content), &body); err != nil || body.ImageKey == "" {
			return "", nil
		}
		return "", []string{body.ImageKey}
	}

	raw := []byte(content)
	var locales map[string]json.RawMessage
	if err := json.Unmarshal(raw, &locales); err == nil {
		if _, ok := locales["content"]; !ok {
			for _, key := range []string{"zh_cn", "en_us", "ja_jp"} {
				if v, ok := locales[key]; ok {
					raw = v
					break
				}
			}
		}
	}
	var body struct {
		Title   string          `json:"title"`
		Content [][]postElement `json:"content"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", nil
	}
	var lines []string
	if title := strings.TrimSpace(body.Title); title != "" {
		lines = append(lines, title)
	}
	var keys []string
	for _, row := range body.Content {
		var parts []string
		for _, node := range row {
			switch node.Tag {
			case "text", "a":
				if node.Text != "" {
					parts = append(parts, node.Text)
				}
			case "img":
				if node.ImageKey != "" {
					keys = append(keys, node.ImageKey)
				}
			}
		}
		if len(parts) > 0 {
			lines = append(lines, strings.Join(parts, ""))
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), keys
}

type postElement struct {
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	ImageKey string `json:"image_key"`
}

// handleAgentRun 是连接飞书与底层引擎的桥梁
func (b *FeishuBot) handleAgentRun(chatId string, prompt string, images []schema.Image) {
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
	err := b.engine.Run(ctx, session, prompt, images, reporter)
	if err != nil {
		log.Printf("[Feishu] 会话 %s 运行失败: %v\n", sessionID, err)
		reporter.sendMsg(fmt.Sprintf("❌ Agent 运行崩溃: %v", err))
		return
	}
	reporter.flush()
}

// FeishuReporter 将引擎的输出格式化后发给飞书。
// 工具调用细节只写日志；聊天里先发第一句说明，结束后再发最终回复。
type FeishuReporter struct {
	mu       sync.Mutex
	client   *lark.Client
	chatId   string
	hasFirst bool
	latest   string
}

// sendMsg 封装了调用飞书 OpenAPI 发送卡片 / 文本的操作
func (r *FeishuReporter) sendMsg(text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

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

	resp, err := r.client.Im.Message.Create(context.Background(), msgReq)
	if err == nil && !resp.Success() {
		err = fmt.Errorf("code=%d, msg=%s", resp.Code, resp.Msg)
	}
	if err != nil {
		log.Printf("[Feishu] 发送消息到会话 %s 失败: %v\n", r.chatId, err)
	}
	return err
}

func (r *FeishuReporter) OnThinking(ctx context.Context) {
	r.sendMsg("🤔 正在慢思考…")
}

func (r *FeishuReporter) OnToolCall(ctx context.Context, toolName string, args string) {
	log.Printf("[Feishu] 调用 %s 参数：%s\n", toolName, observability.Truncate(args, maxChatArgsRunes))
}

func (r *FeishuReporter) OnToolResult(ctx context.Context, toolName string, result string, isError bool) {
	if isError {
		log.Printf("[Feishu] %s 执行失败：%s\n", toolName, observability.Truncate(result, maxChatErrorRunes))
		return
	}
	log.Printf("[Feishu] %s 执行成功\n", toolName)
}

func (r *FeishuReporter) OnMessage(ctx context.Context, content string) {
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
func (r *FeishuReporter) flush() {
	r.mu.Lock()
	latest := r.latest
	r.latest = ""
	r.mu.Unlock()
	if latest != "" {
		r.sendMsg(latest)
	}
}

// PromptApproval 以文本口令的方式请求审批，用户回复的 /approve、/reject 由指令路由处理
func (r *FeishuReporter) PromptApproval(ctx context.Context, req approval.Request) error {
	return r.sendMsg(fmt.Sprintf("⚠️ 高危操作审批\n工具：%s\n参数：%s\n任务 ID：%s\n请回复 /approve %s 放行，或 /reject %s 拒绝",
		req.ToolName, observability.Truncate(req.Args, maxChatArgsRunes), req.ID, req.ID, req.ID))
}

// 编译时类型检查：确保 FeishuReporter 实现了 Reporter 与审批接口
var (
	_ engine.Reporter   = (*FeishuReporter)(nil)
	_ approval.Prompter = (*FeishuReporter)(nil)
)
