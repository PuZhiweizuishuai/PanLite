package service

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"panlite/internal/config"
	errs "panlite/internal/pkg/errors"
)

// 登录防撞库：三维失败计数 + 滑动窗口 + 指数退避锁定（替代单一 IP+账号计数）。
//
//	ip_account：同一 IP 针对同一账号连续失败 —— 防单点爆破（默认 5 次 / 15 分钟窗口）
//	account：   同一账号跨 IP 失败 —— 防分布式猜解 / 撞库（默认 10 次 / 15 分钟窗口）
//	ip：        同一 IP 跨账号失败 —— 防密码喷洒 / 字典轮询（默认 20 次 / 15 分钟窗口）
//
// 首次锁定 baseLock（默认 15 分钟），同一维度重复触发逐次翻倍，封顶 maxLock（默认 1 小时）；
// 闲置 24 小时后锁定等级衰减归零。成功登录仅清空该账号及「IP+账号」计数，不清空 IP 维度计数
// （避免攻击者用一个自有账号的成功登录反复重置 IP 失败计数）；密码修改 / 重置成功后清空该账号所有维度的锁定。
const (
	dimIPAccount = "ip_account"
	dimAccount   = "account"
	dimIP        = "ip"

	guardMaxEntries    = 50000
	guardSweepInterval = time.Minute
	guardLockDecay     = 24 * time.Hour
)

type loginRule struct {
	dim       string
	threshold int
	window    time.Duration
	baseLock  time.Duration
	maxLock   time.Duration
}

type loginFailureEntry struct {
	count       int       // 当前统计窗口内失败次数
	firstAt     time.Time // 当前统计窗口起点
	lockedUntil time.Time // 锁定截止时间
	lockLevel   int       // 已触发锁定次数（用于指数退避）
	updatedAt   time.Time // 最近失败 / 锁定时间（用于衰减与清理）
}

type loginGuard struct {
	mu         sync.Mutex
	entries    map[string]*loginFailureEntry
	rules      []loginRule
	now        func() time.Time
	lastSweep  time.Time
	maxEntries int
	decay      time.Duration
}

func positiveOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func newLoginGuard(cfg config.RateLimitConfig, now func() time.Time) *loginGuard {
	if now == nil {
		now = time.Now
	}
	window := time.Duration(positiveOr(cfg.FailureWindowSeconds, 900)) * time.Second
	base := time.Duration(positiveOr(cfg.LockBaseSeconds, 900)) * time.Second
	maxLock := time.Duration(positiveOr(cfg.LockMaxSeconds, 3600)) * time.Second
	if maxLock < base {
		maxLock = base
	}
	return &loginGuard{
		entries: make(map[string]*loginFailureEntry),
		rules: []loginRule{
			{dim: dimIPAccount, threshold: positiveOr(cfg.IPAccountMaxFailures, 5), window: window, baseLock: base, maxLock: maxLock},
			{dim: dimAccount, threshold: positiveOr(cfg.AccountMaxFailures, 10), window: window, baseLock: base, maxLock: maxLock},
			{dim: dimIP, threshold: positiveOr(cfg.IPMaxFailures, 20), window: window, baseLock: base, maxLock: maxLock},
		},
		now:        now,
		maxEntries: guardMaxEntries,
		decay:      guardLockDecay,
	}
}

func normalizeGuardKey(ip, login string) (string, string) {
	return strings.TrimSpace(ip), strings.ToLower(strings.TrimSpace(login))
}

func guardKey(dim, ip, login string) string {
	switch dim {
	case dimIPAccount:
		return "ia:" + ip + "|" + login
	case dimAccount:
		return "a:" + login
	default:
		return "i:" + ip
	}
}

// Locked 返回当前登录请求是否处于锁定状态及需等待的最长时间（取三维中的最大值）。
func (g *loginGuard) Locked(ip, login string) (time.Duration, bool) {
	ip, login = normalizeGuardKey(ip, login)
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	var maxWait time.Duration
	locked := false
	for _, rule := range g.rules {
		entry := g.entries[guardKey(rule.dim, ip, login)]
		if entry == nil {
			continue
		}
		if wait := entry.lockedUntil.Sub(now); wait > 0 {
			if wait > maxWait {
				maxWait = wait
			}
			locked = true
		}
	}
	return maxWait, locked
}

// RecordFailure 记录一次登录失败（不存在账号 / 密码错误 / 两步验证失败均计入），
// 达到各维度阈值后在对应维度写入锁定截止时间。
func (g *loginGuard) RecordFailure(ip, login string) {
	ip, login = normalizeGuardKey(ip, login)
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sweepLocked(now)
	for _, rule := range g.rules {
		key := guardKey(rule.dim, ip, login)
		entry := g.entries[key]
		if entry == nil {
			// 写入新条目前先确保容量上限，避免一次失败新增多个维度键造成超额
			for len(g.entries) >= g.maxEntries {
				if !g.evictOldestLocked(now) {
					break
				}
			}
			entry = &loginFailureEntry{}
			g.entries[key] = entry
		}
		if entry.lockedUntil.After(now) {
			// 锁定期间并发到达的失败请求不再叠加计数 / 延长锁定
			continue
		}
		if !entry.updatedAt.IsZero() && now.Sub(entry.updatedAt) > g.decay {
			entry.lockLevel = 0
		}
		// 锁定已过期或统计窗口已过期：重新开始计数窗口
		if !entry.lockedUntil.IsZero() || entry.firstAt.IsZero() || now.Sub(entry.firstAt) > rule.window {
			entry.count = 0
			entry.firstAt = now
			entry.lockedUntil = time.Time{}
		}
		entry.count++
		entry.updatedAt = now
		if entry.count >= rule.threshold {
			entry.lockLevel++
			lockDur := rule.baseLock
			for i := 1; i < entry.lockLevel && lockDur < rule.maxLock; i++ {
				lockDur *= 2
			}
			if lockDur > rule.maxLock {
				lockDur = rule.maxLock
			}
			entry.lockedUntil = now.Add(lockDur)
			entry.count = 0
			entry.firstAt = time.Time{}
		}
	}
}

// Clear 登录成功后清空「IP+账号」与「账号」维度的计数 / 锁定，保留 IP 维度计数。
func (g *loginGuard) Clear(ip, login string) {
	ip, login = normalizeGuardKey(ip, login)
	g.mu.Lock()
	delete(g.entries, guardKey(dimIPAccount, ip, login))
	delete(g.entries, guardKey(dimAccount, ip, login))
	g.mu.Unlock()
}

// ClearAccount 清空某账号在所有 IP 上的计数 / 锁定（改密 / 重置密码 / 管理员重置密码成功后调用）。
func (g *loginGuard) ClearAccount(login string) {
	login = strings.ToLower(strings.TrimSpace(login))
	accountKey := guardKey(dimAccount, "", login)
	suffix := "|" + login
	g.mu.Lock()
	delete(g.entries, accountKey)
	for key := range g.entries {
		if strings.HasPrefix(key, "ia:") && strings.HasSuffix(key, suffix) {
			delete(g.entries, key)
		}
	}
	g.mu.Unlock()
}

// sweepLocked 清理过期条目，防止随机用户名撞库造成内存无限增长（调用方需持有 g.mu）。
func (g *loginGuard) sweepLocked(now time.Time) {
	if len(g.entries) < g.maxEntries && now.Sub(g.lastSweep) < guardSweepInterval {
		return
	}
	g.lastSweep = now
	for key, entry := range g.entries {
		if entry.lockedUntil.After(now) {
			continue
		}
		if now.Sub(entry.updatedAt) > g.decay {
			delete(g.entries, key)
		}
	}
	// 仍超出容量上限时，淘汰最久未更新的非锁定条目
	for len(g.entries) >= g.maxEntries {
		if !g.evictOldestLocked(now) {
			break
		}
	}
}

// evictOldestLocked 淘汰最久未更新的非锁定条目（调用方需持有 g.mu）；全部处于锁定时返回 false。
func (g *loginGuard) evictOldestLocked(now time.Time) bool {
	oldestKey := ""
	var oldest time.Time
	for key, entry := range g.entries {
		if entry.lockedUntil.After(now) {
			continue
		}
		if oldestKey == "" || entry.updatedAt.Before(oldest) {
			oldestKey, oldest = key, entry.updatedAt
		}
	}
	if oldestKey == "" {
		return false
	}
	delete(g.entries, oldestKey)
	return true
}

func lockedLoginError(retry time.Duration) error {
	secs := int(retry.Seconds()) + 1
	if secs < 1 {
		secs = 1
	}
	appErr := errs.WithMessage(errs.ErrLoginLocked, fmt.Sprintf("登录失败次数过多，请 %d 秒后再试", secs))
	appErr.RetryAfter = secs
	return appErr
}
