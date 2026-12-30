package service

import (
	"context"
	"time"

	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// LoginHistoryQuery 是当前用户登录历史查询参数（全部可选）。
type LoginHistoryQuery struct {
	Page     int
	PageSize int
	Success  *bool
	TimeFrom *time.Time
	TimeTo   *time.Time
}

// LoginHistoryDTO 是当前用户自助查看的单条登录尝试记录。
// 不暴露用户 ID / 用户名等内部字段，仅返回定位异常登录所需信息。
type LoginHistoryDTO struct {
	ID         uint64    `json:"id"`
	IP         string    `json:"ip"`
	IPLocation string    `json:"ip_location"`
	UA         string    `json:"ua"`
	Success    bool      `json:"success"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// ListLoginHistory 分页返回当前用户自己的登录尝试记录（成功与失败，最新在前）。
// 仅按登录态中的用户 ID 过滤，避免越权查看他人记录；两步验证挑战（2fa_required）是正常登录流程的中间步骤，不计入失败历史。
func (s *AuthService) ListLoginHistory(ctx context.Context, userID uint64, q LoginHistoryQuery) (*PageResult[LoginHistoryDTO], error) {
	if userID == 0 {
		// 防御性校验：userID 为 0 时仓储层不会启用用户过滤，必须拒绝而非返回全量记录。
		return nil, errs.ErrUnauthorized
	}
	filter := repository.LoginLogFilter{
		UserID:        userID,
		Success:       q.Success,
		ExcludeReason: "2fa_required",
		TimeFrom:      q.TimeFrom,
		TimeTo:        q.TimeTo,
		Page:          q.Page,
		PageSize:      q.PageSize,
	}
	items, total, err := s.store.Logs.ListLoginLogs(ctx, filter)
	if err != nil {
		return nil, err
	}
	norm := normalizedPage(q.Page, q.PageSize)
	dtos := make([]LoginHistoryDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, LoginHistoryDTO{
			ID:         item.ID,
			IP:         item.IP,
			IPLocation: ipLocationOrLookup(item.IPLocation, item.IP),
			UA:         item.UA,
			Success:    item.Success,
			Reason:     item.Reason,
			CreatedAt:  item.CreatedAt,
		})
	}
	return &PageResult[LoginHistoryDTO]{Items: dtos, Total: total, Page: norm.page, PageSize: norm.size}, nil
}
