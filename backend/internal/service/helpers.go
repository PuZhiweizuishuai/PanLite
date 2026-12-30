package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"panlite/internal/model"
	"panlite/internal/repository"
)

// RequestMeta 记录请求来源信息（写登录日志 / 审计日志）。
type RequestMeta struct {
	IP        string
	UserAgent string
}

type requestMetaCtxKey struct{}

// WithRequestMeta 将请求来源信息写入上下文（WebDAV 等非 Gin 入口在 service 层读取用于审计 / 日志）。
func WithRequestMeta(ctx context.Context, meta RequestMeta) context.Context {
	return context.WithValue(ctx, requestMetaCtxKey{}, meta)
}

// RequestMetaFromContext 读取上下文中的请求来源信息；不存在时返回零值。
func RequestMetaFromContext(ctx context.Context) RequestMeta {
	meta, _ := ctx.Value(requestMetaCtxKey{}).(RequestMeta)
	return meta
}

// writeAudit 写入审计日志；失败仅记录日志，不影响主流程。
func writeAudit(ctx context.Context, store *repository.Store, logger *slog.Logger, meta RequestMeta, userID uint64, action, resourceType string, resourceID uint64, detail any) {
	audit := &model.AuditLog{
		UserID:       userID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		IP:           truncate(meta.IP, 64),
		IPLocation:   truncate(lookupIPLocation(meta.IP), 128),
		UA:           truncate(meta.UserAgent, 255),
		CreatedAt:    time.Now(),
	}
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			s := string(b)
			audit.Detail = &s
		}
	}
	if err := store.Logs.CreateAuditLog(ctx, audit); err != nil && logger != nil {
		logger.Warn("写入审计日志失败", "action", action, "error", err)
	}
}

// writeLoginLog 写入登录日志。
func writeLoginLog(ctx context.Context, store *repository.Store, logger *slog.Logger, meta RequestMeta, userID *uint64, username string, success bool, reason string) {
	entry := &model.LoginLog{
		UserID:     userID,
		Username:   truncate(strings.TrimSpace(username), 64),
		IP:         truncate(meta.IP, 64),
		IPLocation: truncate(lookupIPLocation(meta.IP), 128),
		UA:         truncate(meta.UserAgent, 255),
		Success:    success,
		Reason:     truncate(reason, 128),
		CreatedAt:  time.Now(),
	}
	if err := store.Logs.CreateLoginLog(ctx, entry); err != nil && logger != nil {
		logger.Warn("写入登录日志失败", "error", err)
	}
}

// defaultQuotaBytes 读取全局默认配额（0 = 不限）。
func defaultQuotaBytes(ctx context.Context, store *repository.Store) int64 {
	v, ok, err := store.Settings.GetInt64(ctx, model.SettingDefaultQuota)
	if err != nil || !ok || v < 0 {
		return 0
	}
	return v
}

// resolveDefaultPolicy 返回默认存储策略；若无默认标记则回退到首个启用策略。
func resolveDefaultPolicy(ctx context.Context, store *repository.Store) (*model.StoragePolicy, error) {
	p, err := store.Policies.FindDefault(ctx)
	if err == nil {
		return p, nil
	}
	if !repository.IsNotFound(err) {
		return nil, err
	}
	active, err := store.Policies.ListActive(ctx)
	if err != nil {
		return nil, err
	}
	if len(active) == 0 {
		return nil, errNoStoragePolicy
	}
	return &active[0], nil
}

// lookupIPLocation 为 service 包内历史调用提供快捷入口（等价于 LookupIPLocation）。
func lookupIPLocation(ip string) string {
	return LookupIPLocation(ip)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func strPtrOrNil(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return &v
}

func normalizeEmail(v string) *string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return nil
	}
	return &v
}
