package service

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"panlite/internal/model"
	errs "panlite/internal/pkg/errors"
	"panlite/internal/repository"
)

// InviteCodeService 负责邀请码的生成（UUID）、查询与删除。
// 邀请码存储于独立 invite_codes 表，一码一用；注册核销在 AuthService.Register 的事务中原子完成。
type InviteCodeService struct {
	store  *repository.Store
	logger *slog.Logger
}

// NewInviteCodeService 创建邀请码服务。
func NewInviteCodeService(store *repository.Store, logger *slog.Logger) *InviteCodeService {
	return &InviteCodeService{store: store, logger: logger}
}

// InviteCodeDTO 是邀请码管理列表项。
type InviteCodeDTO struct {
	ID                uint64     `json:"id"`
	Code              string     `json:"code"`
	Status            string     `json:"status"`
	CreatedBy         uint64     `json:"created_by"`
	CreatedByUsername string     `json:"created_by_username"`
	UsedBy            *uint64    `json:"used_by"`
	UsedByUsername    string     `json:"used_by_username"`
	UsedAt            *time.Time `json:"used_at"`
	UsedIP            string     `json:"used_ip"`
	UsedIPLocation    string     `json:"used_ip_location"`
	Note              string     `json:"note"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// ListInviteCodesQuery 是邀请码列表查询参数。
type ListInviteCodesQuery struct {
	Page     int
	PageSize int
	Status   string
}

// GenerateInviteCodesInput 是生成邀请码的输入。
type GenerateInviteCodesInput struct {
	Count int    // 生成数量（默认 1，单次最多 20）
	Note  string // 备注（可选，最多 255 字符）
}

// List 分页查询邀请码（可按 unused / used 过滤）。
func (s *InviteCodeService) List(ctx context.Context, q ListInviteCodesQuery) (*PageResult[InviteCodeDTO], error) {
	norm := normalizedPage(q.Page, q.PageSize)
	status := strings.ToLower(strings.TrimSpace(q.Status))
	if status != "" && status != model.InviteCodeStatusUnused && status != model.InviteCodeStatusUsed {
		return nil, validationError("状态仅支持 unused / used")
	}
	items, total, err := s.store.InviteCodes.List(ctx, repository.InviteCodeFilter{
		Status:   status,
		Page:     norm.page,
		PageSize: norm.size,
	})
	if err != nil {
		return nil, err
	}
	return &PageResult[InviteCodeDTO]{
		Items:    s.toDTOs(ctx, items),
		Total:    total,
		Page:     norm.page,
		PageSize: norm.size,
	}, nil
}

// Generate 按 UUID 规则生成邀请码并落库（默认未使用状态）。
func (s *InviteCodeService) Generate(ctx context.Context, meta RequestMeta, actorID uint64, in GenerateInviteCodesInput) ([]InviteCodeDTO, error) {
	count := in.Count
	if count <= 0 {
		count = 1
	}
	if count > 20 {
		return nil, validationError("单次最多生成 20 个邀请码")
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 255 {
		return nil, validationError("备注不能超过 255 个字符")
	}
	now := time.Now()
	codes := make([]model.InviteCode, 0, count)
	for i := 0; i < count; i++ {
		codes = append(codes, model.InviteCode{
			Code:      uuid.NewString(),
			Status:    model.InviteCodeStatusUnused,
			CreatedBy: actorID,
			Note:      note,
			CreatedAt: now,
			UpdatedAt: now,
		})
	}
	if err := s.store.InviteCodes.BatchCreate(ctx, codes); err != nil {
		return nil, err
	}
	ids := make([]uint64, 0, len(codes))
	for i := range codes {
		ids = append(ids, codes[i].ID)
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "invite_code.generate", "invite_code", 0, map[string]any{
		"count": count,
		"ids":   ids,
		"note":  note,
	})
	return s.toDTOs(ctx, codes), nil
}

// Delete 删除未使用的邀请码；已使用的邀请码保留作为使用记录，不允许删除。
func (s *InviteCodeService) Delete(ctx context.Context, meta RequestMeta, actorID, id uint64) error {
	ic, err := s.store.InviteCodes.FindByID(ctx, id)
	if err != nil {
		if repository.IsNotFound(err) {
			return errs.ErrResourceNotFound
		}
		return err
	}
	if ic.Status != model.InviteCodeStatusUnused {
		return validationError("邀请码已被使用，不能删除")
	}
	deleted, err := s.store.InviteCodes.DeleteUnused(ctx, id)
	if err != nil {
		return err
	}
	if !deleted {
		// 并发下刚被注册使用
		return validationError("邀请码已被使用，不能删除")
	}
	writeAudit(ctx, s.store, s.logger, meta, actorID, "invite_code.delete", "invite_code", id, map[string]any{
		"code": ic.Code,
	})
	return nil
}

func (s *InviteCodeService) toDTOs(ctx context.Context, items []model.InviteCode) []InviteCodeDTO {
	usernameByID := make(map[uint64]string)
	loadUser := func(id uint64) {
		if id == 0 {
			return
		}
		if _, ok := usernameByID[id]; ok {
			return
		}
		if u, err := s.store.Users.FindByID(ctx, id); err == nil {
			usernameByID[id] = u.Username
		} else {
			usernameByID[id] = ""
		}
	}
	for i := range items {
		loadUser(items[i].CreatedBy)
		if items[i].UsedBy != nil {
			loadUser(*items[i].UsedBy)
		}
	}
	out := make([]InviteCodeDTO, 0, len(items))
	for i := range items {
		ic := items[i]
		dto := InviteCodeDTO{
			ID:                ic.ID,
			Code:              ic.Code,
			Status:            ic.Status,
			CreatedBy:         ic.CreatedBy,
			CreatedByUsername: usernameByID[ic.CreatedBy],
			UsedBy:            ic.UsedBy,
			UsedAt:            ic.UsedAt,
			UsedIP:            ic.UsedIP,
			UsedIPLocation:    ipLocationOrLookup(ic.UsedIPLocation, ic.UsedIP),
			Note:              ic.Note,
			CreatedAt:         ic.CreatedAt,
			UpdatedAt:         ic.UpdatedAt,
		}
		if ic.UsedBy != nil {
			dto.UsedByUsername = usernameByID[*ic.UsedBy]
		}
		out = append(out, dto)
	}
	return out
}
