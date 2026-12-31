package service

import (
	"context"
	"encoding/csv"
	"strconv"
	"strings"
	"time"

	"panlite/internal/model"
	"panlite/internal/repository"
)

// 管理后台扩展：仪表盘统计、审计 / 登录日志查询与导出、任务中心（docs/04 §3.10）。

// DashboardStats 是 GET /admin/dashboard 的响应。
type DashboardStats struct {
	Users struct {
		Total       int64 `json:"total"`
		Active      int64 `json:"active"`
		Disabled    int64 `json:"disabled"`
		NewLast7Day int64 `json:"new_last_7_days"`
	} `json:"users"`
	Files struct {
		Count   int64 `json:"count"`
		Size    int64 `json:"size"`
		Trashed int64 `json:"trashed"`
	} `json:"files"`
	Shares struct {
		Active int64 `json:"active"`
	} `json:"shares"`
	Tasks struct {
		Pending int64 `json:"pending"`
		Running int64 `json:"running"`
		Done    int64 `json:"done"`
		Failed  int64 `json:"failed"`
	} `json:"tasks"`
	Storage     []StoragePolicyUsage `json:"storage"`
	RecentUsers []AdminUserDTO       `json:"recent_users"`
	RecentAudit []AuditLogDTO        `json:"recent_audit"`
	// StorageQuotaDefault 为全局默认配额（展示参考，0 = 不限）。
	StorageQuotaDefault int64     `json:"storage_quota_default"`
	GeneratedAt         time.Time `json:"generated_at"`
}

// StoragePolicyUsage 是某存储策略的用量统计（含本地存储池剩余可用空间）。
type StoragePolicyUsage struct {
	PolicyID           uint64              `json:"policy_id"`
	Name               string              `json:"name"`
	Driver             string              `json:"driver"`
	Status             string              `json:"status"`
	IsDefault          bool                `json:"is_default"`
	Priority           int                 `json:"priority"`
	FileCount          int64               `json:"file_count"`
	UsedBytes          int64               `json:"used_bytes"`
	TotalBytes         int64               `json:"total_bytes"`
	FreeBytes          int64               `json:"free_bytes"`
	CapacityLimitBytes int64               `json:"capacity_limit_bytes"`
	Capacity           *StorageCapacityDTO `json:"capacity,omitempty"`
}

// Dashboard 汇总管理后台仪表盘数据（docs/01 FR-11）。
func (s *AdminService) Dashboard(ctx context.Context) (*DashboardStats, error) {
	stats := &DashboardStats{GeneratedAt: time.Now()}

	statusCounts, err := s.store.Users.CountByStatus(ctx)
	if err != nil {
		return nil, err
	}
	stats.Users.Total = statusCounts[model.UserStatusActive] + statusCounts[model.UserStatusDisabled]
	stats.Users.Active = statusCounts[model.UserStatusActive]
	stats.Users.Disabled = statusCounts[model.UserStatusDisabled]
	if stats.Users.NewLast7Day, err = s.store.Users.CountCreatedSince(ctx, time.Now().Add(-7*24*time.Hour)); err != nil {
		return nil, err
	}

	if stats.Files.Count, stats.Files.Size, err = s.store.Files.GlobalStats(ctx); err != nil {
		return nil, err
	}
	if stats.Files.Trashed, err = s.store.Files.TrashedTopLevelCount(ctx); err != nil {
		return nil, err
	}
	if stats.Shares.Active, err = s.store.Shares.CountActive(ctx); err != nil {
		return nil, err
	}

	taskCounts, err := s.store.Tasks.CountByStatus(ctx)
	if err != nil {
		return nil, err
	}
	stats.Tasks.Pending = taskCounts[model.TaskStatusPending]
	stats.Tasks.Running = taskCounts[model.TaskStatusRunning]
	stats.Tasks.Done = taskCounts[model.TaskStatusDone]
	stats.Tasks.Failed = taskCounts[model.TaskStatusFailed]

	// 存储分布：全部策略 + 各策略文件统计（未删除文件，不含回收站）
	usageRows, err := s.store.Files.StatsByPolicy(ctx)
	if err != nil {
		return nil, err
	}
	usageByPolicy := make(map[uint64]repository.PolicyUsageRow, len(usageRows))
	for _, row := range usageRows {
		usageByPolicy[row.PolicyID] = row
	}
	policies, err := s.store.Policies.List(ctx)
	if err != nil {
		return nil, err
	}
	stats.Storage = make([]StoragePolicyUsage, 0, len(policies))
	for _, p := range policies {
		usage := StoragePolicyUsage{
			PolicyID:  p.ID,
			Name:      p.Name,
			Driver:    p.Driver,
			Status:    p.Status,
			IsDefault: p.IsDefault,
			Priority:  p.Priority,
		}
		if row, ok := usageByPolicy[p.ID]; ok {
			usage.FileCount = row.FileCount
			usage.UsedBytes = row.UsedBytes
		}
		capacity := computePolicyCapacity(ctx, s.store, &p)
		usage.Capacity = capacity
		usage.TotalBytes = capacity.TotalBytes
		usage.FreeBytes = capacity.FreeBytes
		usage.CapacityLimitBytes = capacity.LimitBytes
		stats.Storage = append(stats.Storage, usage)
	}
	stats.StorageQuotaDefault = defaultQuotaBytes(ctx, s.store)

	recentUsers, err := s.store.Users.RecentLogins(ctx, 5)
	if err != nil {
		return nil, err
	}
	stats.RecentUsers = make([]AdminUserDTO, 0, len(recentUsers))
	for i := range recentUsers {
		stats.RecentUsers = append(stats.RecentUsers, s.toAdminUserDTO(ctx, &recentUsers[i]))
	}

	recentAudit, _, err := s.store.Logs.ListAuditLogs(ctx, repository.AuditLogFilter{Page: 1, PageSize: 10})
	if err != nil {
		return nil, err
	}
	stats.RecentAudit = toAuditLogDTOs(ctx, s.store, recentAudit)
	return stats, nil
}

// AuditLogDTO 是审计日志条目（含操作人简要信息）。
type AuditLogDTO struct {
	ID           uint64    `json:"id"`
	UserID       uint64    `json:"user_id"`
	Username     string    `json:"username"`
	Nickname     string    `json:"nickname"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   uint64    `json:"resource_id"`
	IP           string    `json:"ip"`
	IPLocation   string    `json:"ip_location"`
	UA           string    `json:"ua"`
	Detail       string    `json:"detail"`
	CreatedAt    time.Time `json:"created_at"`
}

// LoginLogDTO 是登录日志条目。
type LoginLogDTO struct {
	ID         uint64    `json:"id"`
	UserID     uint64    `json:"user_id"`
	Username   string    `json:"username"`
	IP         string    `json:"ip"`
	IPLocation string    `json:"ip_location"`
	UA         string    `json:"ua"`
	Success    bool      `json:"success"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// TaskDTO 是任务中心条目。
type TaskDTO struct {
	ID          uint64    `json:"id"`
	Type        string    `json:"type"`
	Status      string    `json:"status"`
	Payload     string    `json:"payload"`
	Result      string    `json:"result"`
	Attempts    int       `json:"attempts"`
	MaxAttempts int       `json:"max_attempts"`
	Error       string    `json:"error"`
	RunAfter    time.Time `json:"run_after"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListLogsQuery 是日志 / 任务查询参数。
type ListLogsQuery struct {
	Page         int
	PageSize     int
	UserID       uint64
	Action       string // 审计日志：动作前缀；任务：类型
	ResourceType string // 审计日志：资源类型；任务：状态
	TimeFrom     *time.Time
	TimeTo       *time.Time
	Username     string // 登录日志：用户名模糊
	Success      *bool  // 登录日志：成功 / 失败
	Export       bool
}

// ParseLogTime 解析查询时间（RFC3339 / YYYY-MM-DD HH:mm:ss / YYYY-MM-DD）。
func ParseLogTime(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", raw, time.Local); err == nil {
		return &t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		return &t, nil
	}
	return nil, validationError("时间格式需为 RFC3339 / YYYY-MM-DD HH:mm:ss / YYYY-MM-DD")
}

// ListAuditLogs 分页查询审计日志（需 audit:view）。
func (s *AdminService) ListAuditLogs(ctx context.Context, q ListLogsQuery) (*PageResult[AuditLogDTO], error) {
	filter := s.buildAuditFilter(q)
	items, total, err := s.store.Logs.ListAuditLogs(ctx, filter)
	if err != nil {
		return nil, err
	}
	return &PageResult[AuditLogDTO]{
		Items:    toAuditLogDTOs(ctx, s.store, items),
		Total:    total,
		Page:     normalizedPage(q.Page, q.PageSize).page,
		PageSize: normalizedPage(q.Page, q.PageSize).size,
	}, nil
}

type pageNorm struct{ page, size int }

func normalizedPage(page, size int) pageNorm {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 50
	}
	return pageNorm{page: page, size: size}
}

func (s *AdminService) buildAuditFilter(q ListLogsQuery) repository.AuditLogFilter {
	filter := repository.AuditLogFilter{
		UserID:       q.UserID,
		Action:       strings.TrimSpace(q.Action),
		ResourceType: strings.TrimSpace(q.ResourceType),
		TimeFrom:     q.TimeFrom,
		TimeTo:       q.TimeTo,
		Page:         q.Page,
		PageSize:     q.PageSize,
	}
	if q.Export {
		filter.ExportLimit = 10000
	}
	return filter
}

// ExportAuditLogs 将审计日志导出为 CSV（UTF-8 BOM，最多 10000 行）。
func (s *AdminService) ExportAuditLogs(ctx context.Context, q ListLogsQuery) ([]byte, error) {
	q.Export = true
	filter := s.buildAuditFilter(q)
	items, _, err := s.store.Logs.ListAuditLogs(ctx, filter)
	if err != nil {
		return nil, err
	}
	dtos := toAuditLogDTOs(ctx, s.store, items)
	var sb strings.Builder
	sb.WriteString("\uFEFF") // BOM，便于 Excel 直接打开
	w := csv.NewWriter(&sb)
	_ = w.Write([]string{"id", "时间", "用户ID", "用户名", "动作", "资源类型", "资源ID", "IP", "IP位置", "UA", "详情"})
	for _, item := range dtos {
		_ = w.Write([]string{
			strconv.FormatUint(item.ID, 10),
			item.CreatedAt.Local().Format("2006-01-02 15:04:05"),
			strconv.FormatUint(item.UserID, 10),
			item.Username,
			item.Action,
			item.ResourceType,
			strconv.FormatUint(item.ResourceID, 10),
			item.IP,
			item.IPLocation,
			item.UA,
			item.Detail,
		})
	}
	w.Flush()
	return []byte(sb.String()), nil
}

// ListLoginLogs 分页查询登录日志（需 audit:view）。
func (s *AdminService) ListLoginLogs(ctx context.Context, q ListLogsQuery) (*PageResult[LoginLogDTO], error) {
	filter := repository.LoginLogFilter{
		UserID:   q.UserID,
		Username: strings.TrimSpace(q.Username),
		Success:  q.Success,
		TimeFrom: q.TimeFrom,
		TimeTo:   q.TimeTo,
		Page:     q.Page,
		PageSize: q.PageSize,
	}
	items, total, err := s.store.Logs.ListLoginLogs(ctx, filter)
	if err != nil {
		return nil, err
	}
	norm := normalizedPage(q.Page, q.PageSize)
	dtos := make([]LoginLogDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, LoginLogDTO{
			ID:         item.ID,
			UserID:     derefUint64(item.UserID),
			Username:   item.Username,
			IP:         item.IP,
			IPLocation: ipLocationOrLookup(item.IPLocation, item.IP),
			UA:         item.UA,
			Success:    item.Success,
			Reason:     item.Reason,
			CreatedAt:  item.CreatedAt,
		})
	}
	return &PageResult[LoginLogDTO]{Items: dtos, Total: total, Page: norm.page, PageSize: norm.size}, nil
}

// ListTasks 分页查询后台任务（需 task:view）。
func (s *AdminService) ListTasks(ctx context.Context, q ListLogsQuery) (*PageResult[TaskDTO], error) {
	filter := repository.TaskListFilter{
		Type:     strings.TrimSpace(q.Action),
		Status:   strings.TrimSpace(q.ResourceType),
		Page:     q.Page,
		PageSize: q.PageSize,
	}
	if filter.Type != "" && !isValidTaskType(filter.Type) {
		return nil, validationError("未知任务类型: " + filter.Type)
	}
	if filter.Status != "" && !isValidTaskStatus(filter.Status) {
		return nil, validationError("状态仅支持 pending / running / done / failed")
	}
	items, total, err := s.store.Tasks.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	norm := normalizedPage(q.Page, q.PageSize)
	dtos := make([]TaskDTO, 0, len(items))
	for _, t := range items {
		dtos = append(dtos, TaskDTO{
			ID:          t.ID,
			Type:        t.Type,
			Status:      t.Status,
			Payload:     derefString(t.Payload),
			Result:      derefString(t.Result),
			Attempts:    t.Attempts,
			MaxAttempts: t.MaxAttempts,
			Error:       t.Error,
			RunAfter:    t.RunAfter,
			CreatedAt:   t.CreatedAt,
			UpdatedAt:   t.UpdatedAt,
		})
	}
	return &PageResult[TaskDTO]{Items: dtos, Total: total, Page: norm.page, PageSize: norm.size}, nil
}

// ---------- 共享辅助 ----------

func toAuditLogDTOs(ctx context.Context, store *repository.Store, items []model.AuditLog) []AuditLogDTO {
	userIDs := make([]uint64, 0, len(items))
	seen := make(map[uint64]struct{}, len(items))
	for _, item := range items {
		if item.UserID > 0 {
			if _, ok := seen[item.UserID]; !ok {
				seen[item.UserID] = struct{}{}
				userIDs = append(userIDs, item.UserID)
			}
		}
	}
	names := make(map[uint64]model.User, len(userIDs))
	for _, uid := range userIDs {
		if u, err := store.Users.FindByID(ctx, uid); err == nil {
			names[uid] = *u
		}
	}
	dtos := make([]AuditLogDTO, 0, len(items))
	for _, item := range items {
		dto := AuditLogDTO{
			ID:           item.ID,
			UserID:       item.UserID,
			Action:       item.Action,
			ResourceType: item.ResourceType,
			ResourceID:   item.ResourceID,
			IP:           item.IP,
			IPLocation:   ipLocationOrLookup(item.IPLocation, item.IP),
			UA:           item.UA,
			CreatedAt:    item.CreatedAt,
		}
		if item.Detail != nil {
			dto.Detail = *item.Detail
		}
		if u, ok := names[item.UserID]; ok {
			dto.Username = u.Username
			dto.Nickname = u.Nickname
		}
		dtos = append(dtos, dto)
	}
	return dtos
}

func isValidTaskType(t string) bool {
	switch t {
	case model.TaskTypeZip, model.TaskTypePurgeTrash, model.TaskTypeCleanUploads,
		model.TaskTypeMigrate, model.TaskTypeRecomputeQuota, model.TaskTypeThumbnail,
		model.TaskTypePurgeHistory:
		return true
	default:
		return false
	}
}

func isValidTaskStatus(st string) bool {
	switch st {
	case model.TaskStatusPending, model.TaskStatusRunning, model.TaskStatusDone, model.TaskStatusFailed:
		return true
	default:
		return false
	}
}

func derefUint64(v *uint64) uint64 {
	if v == nil {
		return 0
	}
	return *v
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
