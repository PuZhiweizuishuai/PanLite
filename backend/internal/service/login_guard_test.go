package service

import (
	"strings"
	"testing"
	"time"

	"panlite/internal/config"
	errs "panlite/internal/pkg/errors"
)

func testGuardConfig() config.RateLimitConfig {
	return config.RateLimitConfig{
		IPAccountMaxFailures: 5,
		AccountMaxFailures:   10,
		IPMaxFailures:        20,
		FailureWindowSeconds: 900,
		LockBaseSeconds:      900,
		LockMaxSeconds:       3600,
	}
}

func testGuardClock(start time.Time) (*loginGuard, *time.Time) {
	now := start
	g := newLoginGuard(testGuardConfig(), func() time.Time { return now })
	return g, &now
}

func TestLoginGuardIPAccountLockAndBackoff(t *testing.T) {
	g, now := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))

	for i := 0; i < 4; i++ {
		g.RecordFailure("203.0.113.1", "Alice")
		if _, locked := g.Locked("203.0.113.1", "alice"); locked {
			t.Fatalf("第 %d 次失败不应锁定", i+1)
		}
	}
	g.RecordFailure("203.0.113.1", "alice")
	wait, locked := g.Locked("203.0.113.1", "ALICE")
	if !locked {
		t.Fatal("第 5 次失败应触发 IP+账号 锁定")
	}
	if wait < 14*time.Minute+59*time.Second || wait > 15*time.Minute {
		t.Fatalf("首次锁定应为 15 分钟，实际 %v", wait)
	}

	// 锁定期间即使有正确密码也应拒绝；锁定到期后放行
	*now = now.Add(15*time.Minute + time.Second)
	if _, locked := g.Locked("203.0.113.1", "alice"); locked {
		t.Fatal("锁定到期后应自动解除")
	}

	// 第二次触发：锁定翻倍为 30 分钟
	for i := 0; i < 5; i++ {
		g.RecordFailure("203.0.113.1", "alice")
	}
	wait, locked = g.Locked("203.0.113.1", "alice")
	if !locked || wait < 29*time.Minute+59*time.Second || wait > 30*time.Minute {
		t.Fatalf("第二次锁定应为 30 分钟，实际 locked=%v wait=%v", locked, wait)
	}
	*now = now.Add(30*time.Minute + time.Second)

	// 第三次触发：60 分钟封顶
	for i := 0; i < 5; i++ {
		g.RecordFailure("203.0.113.1", "alice")
	}
	wait, locked = g.Locked("203.0.113.1", "alice")
	if !locked || wait < 59*time.Minute+59*time.Second || wait > 60*time.Minute {
		t.Fatalf("第三次锁定应封顶 60 分钟，实际 locked=%v wait=%v", locked, wait)
	}
	*now = now.Add(60*time.Minute + time.Second)

	// 继续触发仍封顶 60 分钟
	for i := 0; i < 5; i++ {
		g.RecordFailure("203.0.113.1", "alice")
	}
	wait, locked = g.Locked("203.0.113.1", "alice")
	if !locked || wait > 60*time.Minute {
		t.Fatalf("锁定时长不应超过 60 分钟，实际 locked=%v wait=%v", locked, wait)
	}
}

func TestLoginGuardDecayAfterIdle(t *testing.T) {
	g, now := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 5; i++ {
		g.RecordFailure("203.0.113.2", "bob")
	}
	if _, locked := g.Locked("203.0.113.2", "bob"); !locked {
		t.Fatal("应已锁定")
	}
	// 超过 24 小时无失败：锁定等级衰减归零，再次锁定回到基础时长
	*now = now.Add(25 * time.Hour)
	for i := 0; i < 5; i++ {
		g.RecordFailure("203.0.113.2", "bob")
	}
	wait, locked := g.Locked("203.0.113.2", "bob")
	if !locked || wait < 14*time.Minute+59*time.Second || wait > 15*time.Minute {
		t.Fatalf("闲置衰减后应回到基础锁定时长，实际 locked=%v wait=%v", locked, wait)
	}
}

func TestLoginGuardAccountAcrossIPs(t *testing.T) {
	g, _ := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	// 10 个不同 IP，每个 IP 只对 carol 失败 1 次：ip_account 不触发、IP 维度不触发，账号维度第 10 次触发
	for i := 0; i < 9; i++ {
		ip := "198.51.100." + string(rune('1'+i))
		g.RecordFailure(ip, "carol")
		if _, locked := g.Locked(ip, "carol"); locked {
			t.Fatalf("第 %d 个 IP 不应触发锁定", i+1)
		}
	}
	g.RecordFailure("198.51.100.99", "carol")
	if _, locked := g.Locked("198.51.100.99", "carol"); !locked {
		t.Fatal("跨 IP 累计 10 次失败应触发账号维度锁定")
	}
	// 同一账号在其他全新 IP 上仍应被账号维度锁定
	if _, locked := g.Locked("198.51.100.200", "carol"); !locked {
		t.Fatal("账号维度锁定应对所有 IP 生效")
	}
	// 其他账号不受影响
	if _, locked := g.Locked("198.51.100.200", "dave"); locked {
		t.Fatal("其他账号不应受牵连")
	}
}

func TestLoginGuardIPSprayAcrossAccounts(t *testing.T) {
	g, _ := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 19; i++ {
		login := "spray" + string(rune('a'+i))
		g.RecordFailure("203.0.113.9", login)
		if _, locked := g.Locked("203.0.113.9", login); locked {
			t.Fatalf("第 %d 个账号不应触发锁定", i+1)
		}
	}
	g.RecordFailure("203.0.113.9", "sprayz")
	if _, locked := g.Locked("203.0.113.9", "sprayz"); !locked {
		t.Fatal("同一 IP 跨账号 20 次失败应触发 IP 维度锁定")
	}
	if _, locked := g.Locked("203.0.113.9", "another-account"); !locked {
		t.Fatal("IP 维度锁定应对该 IP 后续任意账号登录生效")
	}
	if _, locked := g.Locked("203.0.113.10", "another-account"); locked {
		t.Fatal("IP 维度锁定不应影响其他 IP")
	}
}

func TestLoginGuardClearKeepsIPDimension(t *testing.T) {
	g, _ := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 18; i++ {
		g.RecordFailure("203.0.113.20", "user"+string(rune('a'+i)))
	}
	// 攻击者用一个自有账号成功登录，不应清空 IP 维度计数
	g.RecordFailure("203.0.113.20", "attacker-owned")
	g.Clear("203.0.113.20", "attacker-owned")
	g.Clear("203.0.113.20", "user0")

	g.RecordFailure("203.0.113.20", "user-another")
	if _, locked := g.Locked("203.0.113.20", "user-another"); !locked {
		t.Fatal("成功登录 / Clear 不应重置 IP 维度计数")
	}
}

func TestLoginGuardClearAccount(t *testing.T) {
	g, _ := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 10; i++ {
		g.RecordFailure("198.51.100."+string(rune('1'+i)), "erin")
	}
	if _, locked := g.Locked("198.51.100.1", "erin"); !locked {
		t.Fatal("账号应已锁定")
	}
	g.ClearAccount("ERIN")
	if _, locked := g.Locked("198.51.100.1", "erin"); locked {
		t.Fatal("ClearAccount 后应解除账号在所有 IP 上的锁定")
	}
	// 清空后需重新累计 5 次才触发 IP+账号 锁定
	for i := 0; i < 4; i++ {
		g.RecordFailure("198.51.100.1", "erin")
	}
	if _, locked := g.Locked("198.51.100.1", "erin"); locked {
		t.Fatal("清空后 4 次失败不应锁定")
	}
	g.RecordFailure("198.51.100.1", "erin")
	if _, locked := g.Locked("198.51.100.1", "erin"); !locked {
		t.Fatal("清空后第 5 次失败应再次锁定")
	}
}

func TestLoginGuardWindowReset(t *testing.T) {
	g, now := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for i := 0; i < 4; i++ {
		g.RecordFailure("203.0.113.30", "frank")
	}
	// 超出统计窗口后重新计数
	*now = now.Add(16 * time.Minute)
	g.RecordFailure("203.0.113.30", "frank")
	if _, locked := g.Locked("203.0.113.30", "frank"); locked {
		t.Fatal("窗口过期后应重新计数，不应锁定")
	}
	for i := 0; i < 4; i++ {
		g.RecordFailure("203.0.113.30", "frank")
	}
	if _, locked := g.Locked("203.0.113.30", "frank"); !locked {
		t.Fatal("新窗口内累计 5 次失败应锁定")
	}
}

func TestLoginGuardEntryCap(t *testing.T) {
	g, _ := testGuardClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	g.maxEntries = 50
	for i := 0; i < 500; i++ {
		g.RecordFailure("203.0.113.40", "random-"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('0'+i/26%10)))
	}
	if len(g.entries) > g.maxEntries {
		t.Fatalf("条目数 %d 应被限制在 %d 以内", len(g.entries), g.maxEntries)
	}
}

func TestLockedLoginErrorRetryAfter(t *testing.T) {
	err := lockedLoginError(90 * time.Second)
	appErr, ok := err.(*errs.Error)
	if !ok {
		t.Fatalf("应返回 *errs.Error，实际 %T", err)
	}
	if appErr.Code != errs.CodeLoginLocked || appErr.RetryAfter != 91 {
		t.Fatalf("锁定错误 code=%d retryAfter=%d", appErr.Code, appErr.RetryAfter)
	}
	if !strings.Contains(appErr.Message, "秒后再试") {
		t.Fatalf("锁定错误文案应包含重试时间: %q", appErr.Message)
	}
}
