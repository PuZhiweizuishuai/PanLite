package service

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

const (
	// chatWSTicketTTL WS 一次性连接票据有效期（docs/12 §6.2：30s，一次性消费）。
	chatWSTicketTTL = 30 * time.Second
)

// chatWSTicket 是一次性 WS 连接票据对应的身份信息。
type chatWSTicket struct {
	userID    uint64
	sessionID string
	expiresAt time.Time
}

// ChatTicketManager 管理一次性 WebSocket 连接票据（内存存储，单实例）。
// 票据不写入 access log：WS 握手既可用 Authorization 头，也可用 ?ticket= 查询参数，
// 前端优先使用浏览器 WebSocket 无法自定义请求头 → 走 ticket；服务端日志中间件只记录 path 不记录 query。
type ChatTicketManager struct {
	mu      sync.Mutex
	tickets map[string]chatWSTicket
	now     func() time.Time
}

// NewChatTicketManager 创建票据管理器。
func NewChatTicketManager() *ChatTicketManager {
	return &ChatTicketManager{
		tickets: make(map[string]chatWSTicket),
		now:     time.Now,
	}
}

// SetNow 注入时钟（测试使用）。
func (m *ChatTicketManager) SetNow(fn func() time.Time) {
	if fn != nil {
		m.now = fn
	}
}

// Issue 签发一次性 ticket（32 字节随机，base64url 无填充）。
func (m *ChatTicketManager) Issue(userID uint64, sessionID string) (string, time.Time, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	now := m.now()
	exp := now.Add(chatWSTicketTTL)
	m.mu.Lock()
	defer m.mu.Unlock()
	// 顺带清理过期票据，避免 map 无限增长
	for k, v := range m.tickets {
		if !now.Before(v.expiresAt) {
			delete(m.tickets, k)
		}
	}
	m.tickets[token] = chatWSTicket{userID: userID, sessionID: sessionID, expiresAt: exp}
	return token, exp, nil
}

// Consume 校验并消费 ticket：无论成功与否都删除，保证一次性。
func (m *ChatTicketManager) Consume(token string) (userID uint64, sessionID string, ok bool) {
	if token == "" {
		return 0, "", false
	}
	m.mu.Lock()
	entry, exists := m.tickets[token]
	if exists {
		delete(m.tickets, token)
	}
	m.mu.Unlock()
	if !exists || !m.now().Before(entry.expiresAt) {
		return 0, "", false
	}
	return entry.userID, entry.sessionID, true
}
