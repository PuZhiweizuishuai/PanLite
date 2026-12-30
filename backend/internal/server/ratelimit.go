package server

import (
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	errors "panlite/internal/pkg/errors"
	"panlite/internal/pkg/response"
)

type ipLimiterEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// ipRateLimiter 按 IP 维护令牌桶（docs/07 §2.1：登录按 IP + 账号令牌桶，429 + Retry-After）。
type ipRateLimiter struct {
	mu       sync.Mutex
	entries  map[string]*ipLimiterEntry
	rps      float64
	burst    int
	maxIdle  time.Duration
	maxItems int
}

func newIPRateLimiter(rps float64, burst int) *ipRateLimiter {
	return &ipRateLimiter{
		entries:  make(map[string]*ipLimiterEntry),
		rps:      rps,
		burst:    burst,
		maxIdle:  10 * time.Minute,
		maxItems: 4096,
	}
}

func (l *ipRateLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) >= l.maxItems {
		for k, e := range l.entries {
			if now.Sub(e.lastSeen) > l.maxIdle {
				delete(l.entries, k)
			}
		}
	}
	entry, ok := l.entries[key]
	if !ok {
		entry = &ipLimiterEntry{limiter: rate.NewLimiter(rate.Limit(l.rps), l.burst)}
		l.entries[key] = entry
	}
	entry.lastSeen = now
	res := entry.limiter.ReserveN(now, 1)
	if !res.OK() {
		return false, time.Second
	}
	if delay := res.DelayFrom(now); delay > 0 {
		res.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// IPRateLimit 创建按客户端 IP 的限流中间件；enabled=false 或 qps<=0 时直接放行。
// 突发容量默认取 ceil(qps)，即按令牌桶每秒补充 qps 个、最多积压 burst 个请求。
func IPRateLimit(enabled bool, qps float64) gin.HandlerFunc {
	return IPRateLimitWithBurst(enabled, qps, 0)
}

// IPRateLimitWithBurst 创建按客户端 IP 的令牌桶限流中间件，可显式指定突发容量 burst（<=0 时取 ceil(qps)）。
func IPRateLimitWithBurst(enabled bool, qps float64, burst int) gin.HandlerFunc {
	if !enabled || qps <= 0 {
		return func(c *gin.Context) { c.Next() }
	}
	if burst < 1 {
		burst = int(math.Ceil(qps))
	}
	if burst < 1 {
		burst = 1
	}
	limiter := newIPRateLimiter(qps, burst)
	return func(c *gin.Context) {
		ok, retry := limiter.allow(c.ClientIP(), time.Now())
		if !ok {
			writeRateLimitReject(c, retry)
			return
		}
		c.Next()
	}
}

// GlobalRateLimit 创建全局共享的令牌桶限流中间件（所有客户端 IP 合计），
// 用于给登录 / 注册等需要执行 Argon2 密码哈希的接口设置总吞吐上限，防止分布式撞库压垮 CPU / 内存。
func GlobalRateLimit(enabled bool, qps float64, burst int) gin.HandlerFunc {
	if !enabled || qps <= 0 {
		return func(c *gin.Context) { c.Next() }
	}
	if burst < 1 {
		burst = int(math.Ceil(qps))
	}
	if burst < 1 {
		burst = 1
	}
	limiter := rate.NewLimiter(rate.Limit(qps), burst)
	return func(c *gin.Context) {
		now := time.Now()
		res := limiter.ReserveN(now, 1)
		if !res.OK() {
			writeRateLimitReject(c, time.Second)
			return
		}
		if delay := res.DelayFrom(now); delay > 0 {
			res.CancelAt(now)
			writeRateLimitReject(c, delay)
			return
		}
		c.Next()
	}
}

func writeRateLimitReject(c *gin.Context, retry time.Duration) {
	secs := int(math.Ceil(retry.Seconds()))
	if secs < 1 {
		secs = 1
	}
	c.Header("Retry-After", strconv.Itoa(secs))
	response.Fail(c, errors.ErrRateLimited)
}
