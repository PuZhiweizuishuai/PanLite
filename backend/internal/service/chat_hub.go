package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	chatWSWriteTimeout   = 10 * time.Second
	chatWSPingInterval   = 30 * time.Second
	chatWSReadLimitBytes = 64 * 1024
	chatWSRecheckEvery   = 5 * time.Minute
	chatWSSendBuffer     = 64
)

// chatWSEnvelope 是聊天 WebSocket 上下行的统一 JSON 信封（docs/12 §6.2）。
type chatWSEnvelope struct {
	V    int    `json:"v"`
	Type string `json:"type"`
	Ts   int64  `json:"ts"`
	Data any    `json:"data"`
}

func newChatWSEnvelope(eventType string, data any) any {
	return chatWSEnvelope{V: 1, Type: eventType, Ts: time.Now().UnixMilli(), Data: data}
}

// ChatClient 表示一条已通过鉴权的聊天 WebSocket 连接。
type ChatClient struct {
	hub       *ChatHub
	id        uint64
	userID    uint64
	sessionID string
	conn      *websocket.Conn
	send      chan []byte
	done      chan struct{}
	closeOnce sync.Once
	createdAt time.Time
}

// ID 返回连接 ID（用于区分 message.ack 的发起连接）。
func (c *ChatClient) ID() uint64 { return c.id }

// UserID 返回连接所属用户 ID。
func (c *ChatClient) UserID() uint64 { return c.userID }

// ChatHub 管理全部聊天 WebSocket 连接：按用户索引、单用户并发上限、广播与优雅关闭。
type ChatHub struct {
	mu       sync.RWMutex
	clients  map[uint64]map[*ChatClient]struct{}
	maxConns int
	logger   *slog.Logger

	// onMessage 处理客户端上行消息（由 ChatService 注入）。
	onMessage func(ctx context.Context, client *ChatClient, payload []byte)
	// validate 周期性复核连接身份（用户状态 / 会话族 / 聊天开关），返回 false 则断开。
	validate func(ctx context.Context, userID uint64, sessionID string) bool

	seq    atomic.Uint64
	closed atomic.Bool
}

// NewChatHub 创建连接中心。
func NewChatHub(maxConnsPerUser int, logger *slog.Logger) *ChatHub {
	if maxConnsPerUser <= 0 {
		maxConnsPerUser = 5
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &ChatHub{
		clients:  make(map[uint64]map[*ChatClient]struct{}),
		maxConns: maxConnsPerUser,
		logger:   logger,
	}
}

// SetHandlers 注入上行消息回调与连接身份复核回调（须在 Serve 之前设置）。
func (h *ChatHub) SetHandlers(onMessage func(ctx context.Context, client *ChatClient, payload []byte), validate func(ctx context.Context, userID uint64, sessionID string) bool) {
	h.onMessage = onMessage
	h.validate = validate
}

// Serve 接管一条已鉴权的 WebSocket 连接，阻塞直到连接关闭或服务关闭。
func (h *ChatHub) Serve(ctx context.Context, userID uint64, sessionID string, conn *websocket.Conn) {
	if h.closed.Load() {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	conn.SetReadLimit(chatWSReadLimitBytes)
	client := &ChatClient{
		hub:       h,
		id:        h.seq.Add(1),
		userID:    userID,
		sessionID: sessionID,
		conn:      conn,
		send:      make(chan []byte, chatWSSendBuffer),
		done:      make(chan struct{}),
		createdAt: time.Now(),
	}
	h.register(client)

	go h.writeLoop(client)
	go h.recheckLoop(client)

	// 读循环：当前 goroutine 阻塞读取，直到对端关闭 / 读错误
	for {
		select {
		case <-client.done:
			return
		default:
		}
		msgType, data, err := conn.Read(ctx)
		if err != nil {
			h.unregister(client)
			return
		}
		if msgType != websocket.MessageText {
			continue
		}
		if h.onMessage != nil {
			h.onMessage(ctx, client, data)
		}
	}
}

func (h *ChatHub) register(c *ChatClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed.Load() {
		c.close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	set := h.clients[c.userID]
	if set == nil {
		set = make(map[*ChatClient]struct{})
		h.clients[c.userID] = set
	}
	// 超出单用户并发上限：踢掉最旧的连接
	for len(set) >= h.maxConns {
		var oldest *ChatClient
		for existing := range set {
			if oldest == nil || existing.createdAt.Before(oldest.createdAt) {
				oldest = existing
			}
		}
		if oldest == nil {
			break
		}
		delete(set, oldest)
		oldest.sendEvent("auth.expired", map[string]any{"reason": "too_many_connections", "message": "连接数超出上限，已被新连接替换"})
		oldest.close(websocket.StatusPolicyViolation, "too many connections")
	}
	set[c] = struct{}{}
}

func (h *ChatHub) unregister(c *ChatClient) {
	h.mu.Lock()
	if set := h.clients[c.userID]; set != nil {
		delete(set, c)
		if len(set) == 0 {
			delete(h.clients, c.userID)
		}
	}
	h.mu.Unlock()
	c.close(websocket.StatusNormalClosure, "")
}

func (h *ChatHub) writeLoop(c *ChatClient) {
	ticker := time.NewTicker(chatWSPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case data := <-c.send:
			ctx, cancel := context.WithTimeout(context.Background(), chatWSWriteTimeout)
			err := c.conn.Write(ctx, websocket.MessageText, data)
			cancel()
			if err != nil {
				h.unregister(c)
				return
			}
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), chatWSWriteTimeout)
			err := c.conn.Ping(ctx)
			cancel()
			if err != nil {
				h.unregister(c)
				return
			}
		}
	}
}

// recheckLoop 每 5 分钟复核用户状态、refresh token 族与聊天总开关（docs/12 §6.2）。
func (h *ChatHub) recheckLoop(c *ChatClient) {
	ticker := time.NewTicker(chatWSRecheckEvery)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			if h.validate == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ok := h.validate(ctx, c.userID, c.sessionID)
			cancel()
			if !ok {
				c.sendEvent("auth.expired", map[string]any{"reason": "session_invalid", "message": "登录状态已失效或聊天功能已关闭，请重新连接"})
				c.close(websocket.StatusPolicyViolation, "session invalid")
				h.unregister(c)
				return
			}
		}
	}
}

// sendEvent 向本连接异步投递事件（写缓冲满或连接已关闭时静默丢弃，交给慢连接断开机制）。
func (c *ChatClient) sendEvent(eventType string, data any) {
	b, err := json.Marshal(newChatWSEnvelope(eventType, data))
	if err != nil {
		return
	}
	select {
	case c.send <- b:
	case <-c.done:
	default:
		// 发送缓冲已满：认为连接过慢，主动断开避免拖慢广播
		c.close(websocket.StatusPolicyViolation, "slow consumer")
	}
}

func (c *ChatClient) close(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close(code, reason)
	})
}

// SendToClient 向指定连接推送事件。
func (h *ChatHub) SendToClient(c *ChatClient, eventType string, data any) {
	if c == nil {
		return
	}
	c.sendEvent(eventType, data)
}

// SendToUser 向某用户的全部连接推送事件。
func (h *ChatHub) SendToUser(userID uint64, eventType string, data any) {
	h.mu.RLock()
	conns := make([]*ChatClient, 0, len(h.clients[userID]))
	for c := range h.clients[userID] {
		conns = append(conns, c)
	}
	h.mu.RUnlock()
	for _, c := range conns {
		c.sendEvent(eventType, data)
	}
}

// SendToUsers 向多个用户的全部连接推送同一事件。
func (h *ChatHub) SendToUsers(userIDs []uint64, eventType string, data any) {
	seen := make(map[uint64]struct{}, len(userIDs))
	for _, uid := range userIDs {
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		h.SendToUser(uid, eventType, data)
	}
}

// OnlineCount 返回当前在线连接总数（测试 / 观测使用）。
func (h *ChatHub) OnlineCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for _, set := range h.clients {
		n += len(set)
	}
	return n
}

// Close 优雅关闭全部连接（服务退出时调用）。
func (h *ChatHub) Close() {
	if !h.closed.CompareAndSwap(false, true) {
		return
	}
	h.mu.Lock()
	all := make([]*ChatClient, 0)
	for uid, set := range h.clients {
		for c := range set {
			all = append(all, c)
		}
		delete(h.clients, uid)
	}
	h.mu.Unlock()
	for _, c := range all {
		c.sendEvent("auth.expired", map[string]any{"reason": "server_shutdown", "message": "服务正在重启，请稍后重连"})
		c.close(websocket.StatusGoingAway, "server shutting down")
	}
}
