// Package approval 实现高危工具调用的人工审批：
// 引擎协程在 Middleware 中挂起等待，机器人回调协程通过 Resolve 传回放行或拒绝的结果。
package approval

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
)

// ErrNotFound 审批任务不存在、已处理、已超时，或不属于发起审批的会话
var ErrNotFound = errors.New("审批任务不存在或已处理")

// Request 一次待审批的工具调用
type Request struct {
	ID        string
	SessionID string
	ToolName  string
	Args      string
}

// Result 审批结果，Reason 在拒绝时回传给模型
type Result struct {
	Allowed bool
	Reason  string
}

// Prompter 由各机器人的 Reporter 实现，负责把审批请求发到触发它的会话
type Prompter interface {
	PromptApproval(ctx context.Context, req Request) error
}

type prompterKey struct{}
type sessionKey struct{}

// WithPrompter 绑定当前会话的审批渠道
func WithPrompter(ctx context.Context, p Prompter) context.Context {
	return context.WithValue(ctx, prompterKey{}, p)
}

func PrompterFrom(ctx context.Context) (Prompter, bool) {
	p, ok := ctx.Value(prompterKey{}).(Prompter)
	return p, ok && p != nil
}

// WithSession 绑定当前会话 ID，审批结果只接受来自同一会话的回复
func WithSession(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, sessionKey{}, sessionID)
}

func SessionFrom(ctx context.Context) string {
	id, _ := ctx.Value(sessionKey{}).(string)
	return id
}

type pendingTask struct {
	sessionID string
	ch        chan Result
}

// Manager 基于 channel 在引擎协程与机器人回调协程之间传递审批结果，并发安全
type Manager struct {
	mu      sync.Mutex
	pending map[string]*pendingTask
	timeout time.Duration
}

func NewManager(timeout time.Duration) *Manager {
	return &Manager{
		pending: make(map[string]*pendingTask),
		timeout: timeout,
	}
}

// Wait 发出审批请求并挂起当前协程，直到收到结果、超时或 ctx 取消；后两者均视为拒绝
func (m *Manager) Wait(ctx context.Context, req Request) Result {
	p, ok := PrompterFrom(ctx)
	if !ok {
		return Result{Reason: "当前渠道不支持人工审批，高危操作已被自动拒绝"}
	}

	task := &pendingTask{sessionID: req.SessionID, ch: make(chan Result, 1)}
	req.ID = m.register(task)
	defer m.remove(req.ID)

	if err := p.PromptApproval(ctx, req); err != nil {
		log.Printf("[Approval] 发送审批请求失败 (TaskID: %s): %v\n", req.ID, err)
		return Result{Reason: "审批请求发送失败，高危操作已被自动拒绝"}
	}
	log.Printf("[Approval] 已发送审批请求 (TaskID: %s, Session: %s)，协程挂起等待...\n", req.ID, req.SessionID)

	timer := time.NewTimer(m.timeout)
	defer timer.Stop()

	select {
	case r := <-task.ch:
		return r
	case <-timer.C:
		log.Printf("[Approval] 审批超时 (TaskID: %s)\n", req.ID)
		return Result{Reason: fmt.Sprintf("审批等待超时（%s），已自动拒绝", m.timeout)}
	case <-ctx.Done():
		return Result{Reason: "任务已取消，审批自动失效"}
	}
}

// Resolve 由机器人回调协程调用，唤醒挂起的引擎协程；同一任务只有第一次调用生效
func (m *Manager) Resolve(sessionID, id string, allowed bool, reason string) error {
	m.mu.Lock()
	task, ok := m.pending[id]
	if !ok || task.sessionID != sessionID {
		m.mu.Unlock()
		return ErrNotFound
	}
	delete(m.pending, id)
	m.mu.Unlock()

	log.Printf("[Approval] 收到审批结果 (TaskID: %s, Allowed: %v)\n", id, allowed)
	task.ch <- Result{Allowed: allowed, Reason: reason}
	return nil
}

func (m *Manager) register(task *pendingTask) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for {
		id := newID()
		if _, exists := m.pending[id]; !exists {
			m.pending[id] = task
			return id
		}
	}
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	delete(m.pending, id)
	m.mu.Unlock()
}

// newID 生成 6 位十六进制短 ID，便于在聊天中手动输入
func newID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
