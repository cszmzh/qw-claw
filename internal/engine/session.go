// internal/engine/session.go
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/cszmzh/qw-claw/internal/observability"
	"github.com/cszmzh/qw-claw/internal/schema"
)

// Settings 会话级配置，可通过聊天指令切换，下一次 Run 生效
type Settings struct {
	Model string
	Mode  Mode
}

// Session 代表了一次持续的人机交互过程。它负责维护该会话的完整历史。
type Session struct {
	ID        string
	WorkDir   string // 该会话绑定的物理工作区
	CreatedAt time.Time
	UpdatedAt time.Time

	settings Settings
	// 会话累计的 Token 消耗与花费，由 CostTracker 经 ctx 上报
	bill observability.Bill
	// 存放此 Session 中所有的用户输入、大模型回复和工具调用结果
	history []schema.Message
	mu      sync.RWMutex // 读写锁，防止并发读写历史时发生 Data Race
	runMu   sync.Mutex   // 同一次会话同时只跑一个 Run，避免两条消息的工具闭环交错
}

func NewSession(id string, workDir string) *Session {
	return &Session{
		ID:        id,
		WorkDir:   workDir,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
		history:   make([]schema.Message, 0),
	}
}

// Append 线程安全地向 Session 中追加消息
func (s *Session) Append(msgs ...schema.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append(s.history, msgs...)
	s.UpdatedAt = time.Now()

	// TODO：在真实的工业级实现中（如 Claude Code）
	// 会在这里将 s.history 以 JSONL 的格式 Append 到 workDir/.qw-claw/sessions/xxx.jsonl 中。
	// s.SaveToDisk()
}

func (s *Session) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Session) UpdateSettings(fn func(*Settings)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.settings)
	s.UpdatedAt = time.Now()
}

// RecordUsage 累加一次模型调用的消耗，返回累计后的账单
func (s *Session) RecordUsage(promptTokens, cachedTokens, completionTokens int, costCNY float64) observability.Bill {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bill.PromptTokens += promptTokens
	s.bill.CachedTokens += cachedTokens
	s.bill.CompletionTokens += completionTokens
	s.bill.CostCNY += costCNY
	return s.bill
}

func (s *Session) Bill() observability.Bill {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bill
}

var _ observability.UsageRecorder = (*Session)(nil)

// History 返回会话历史的副本。
func (s *Session) History() []schema.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	res := make([]schema.Message, len(s.history))
	copy(res, s.history)
	return res
}

// Replace 用新的历史替换会话。摘要后只保留摘要和近期原文。
func (s *Session) Replace(msgs []schema.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.history = append([]schema.Message(nil), msgs...)
	s.UpdatedAt = time.Now()
}

// GetWorkingMemory 驾驭工程的核心
// 它不返回全量历史，而是从后往前截取最近的 N 条消息，形成 Agent 的“短期工作记忆”
// 更完善的做法：Token 感知截断和摘要接力
func (s *Session) GetWorkingMemory(limit int) []schema.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()

	total := len(s.history)
	if total <= limit || limit <= 0 {
		// 如果历史总量小于限制，或者不设限，全量返回 (需要深拷贝以防外部修改)
		res := make([]schema.Message, total)
		copy(res, s.history)
		return res
	}

	// 截取最近的 limit 条消息
	res := make([]schema.Message, limit)
	copy(res, s.history[total-limit:])

	// 注意：大模型 API 强制要求历史消息的连续性
	// 如果我们截断的第一条消息恰好是一个 ToolResult（RoleUser 且含有 ToolCallID）
	// 但发出这个请求的 ToolCall 被我们截断抛弃了，大模型 API 会直接报 400 Bad Request。
	// 因此，如果切片首条属于“孤儿”工具响应，我们必须将其强行舍弃，顺延到下一条正常的 User/Assistant 消息。
	for len(res) > 0 {
		if res[0].Role == schema.RoleUser && res[0].ToolCallID != "" {
			res = res[1:]
		} else {
			break
		}
	}

	return res
}

// ==========================================
// 全局 Session Manager: 用于多用户/多终端隔离
// ==========================================

type SessionManager struct {
	sessions map[string]*Session
	routes   map[string]string // 会话 ID -> 专属工作区
	defaults Settings          // 新建会话的默认配置
	mu       sync.RWMutex
}

// SetDefaults 设置新建会话的默认配置，仅对之后新建的会话生效
func (sm *SessionManager) SetDefaults(s Settings) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.defaults = s
}

var GlobalSessionMgr = NewSessionManager()

func NewSessionManager() *SessionManager {
	return &SessionManager{sessions: make(map[string]*Session)}
}

// SetWorkDirRoutes 设置会话到工作区的路由，仅对之后新建的会话生效
func (sm *SessionManager) SetWorkDirRoutes(routes map[string]string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.routes = routes
}

// GetOrCreate 获取或创建一个会话；新建时优先使用路由中配置的工作区
func (sm *SessionManager) GetOrCreate(id string, defaultWorkDir string) *Session {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if session, exists := sm.sessions[id]; exists {
		return session
	}
	workDir := defaultWorkDir
	if dir, ok := sm.routes[id]; ok && dir != "" {
		workDir = dir
	}
	session := NewSession(id, workDir)
	session.settings = sm.defaults
	sm.sessions[id] = session
	return session
}

// Reset 以同一 ID 新建会话：清空历史，保留工作区与配置。
// 正在运行的 Run 仍持有旧 Session，不受影响
func (sm *SessionManager) Reset(id string, defaultWorkDir string) *Session {
	old := sm.GetOrCreate(id, defaultWorkDir)

	sm.mu.Lock()
	defer sm.mu.Unlock()
	session := NewSession(id, old.WorkDir)
	session.settings = old.Settings()
	sm.sessions[id] = session
	return session
}

// LoadWorkDirRoutes 读取 {"会话ID": "工作区路径"} 格式的路由配置，文件不存在时返回空路由
func LoadWorkDirRoutes(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	routes := map[string]string{}
	if err := json.Unmarshal(data, &routes); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	return routes, nil
}
