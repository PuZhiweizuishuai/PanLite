// Package service 放置业务编排、数据权限与事务（docs/02 §4）。
package service

import (
	"fmt"
	"strings"
	"time"

	"panlite/internal/model"
)

// UserDTO 是用户对外展示信息（不含密码哈希等敏感字段）。
type UserDTO struct {
	ID                  uint64     `json:"id"`
	Username            string     `json:"username"`
	Email               string     `json:"email"`
	Nickname            string     `json:"nickname"`
	Avatar              string     `json:"avatar"`
	Bio                 string     `json:"bio"`
	Status              string     `json:"status"`
	DefaultPolicyID     uint64     `json:"default_policy_id"`
	Language            string     `json:"language"`
	Theme               string     `json:"theme"`
	DefaultView         string     `json:"default_view"`
	MustChangePassword  bool       `json:"must_change_password"`
	TOTPEnabled         bool       `json:"totp_enabled"`
	Email2FAEnabled     bool       `json:"email_2fa_enabled"`
	WebDAVEnabled       bool       `json:"webdav_enabled"`
	LastLoginAt         *time.Time `json:"last_login_at"`
	LastLoginIP         string     `json:"last_login_ip"`
	LastLoginIPLocation string     `json:"last_login_ip_location"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// RoleBrief 是角色简要信息。
type RoleBrief struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

// Profile 是 GET /users/me 返回的「资料 + 角色 + 权限点」。
type Profile struct {
	UserDTO
	Roles       []RoleBrief `json:"roles"`
	Permissions []string    `json:"permissions"` // 形如 "file:read"
	// ChatEnabled 即时聊天功能总开关（前端据此显示 / 隐藏顶栏聊天入口）。
	ChatEnabled bool `json:"chat_enabled"`
	// ShareDirectEnabled 直链分享功能总开关（前端据此决定是否显示直链分享选项，仍需具备 share:direct 权限）。
	ShareDirectEnabled bool `json:"share_direct_enabled"`
	// OfflineEnabled 离线下载功能总开关（前端据此显示 / 隐藏离线下载入口与传输列表离线分栏，仍需具备 offline:use 权限）。
	OfflineEnabled bool `json:"offline_enabled"`
}

// AuthResult 是注册 / 登录 / 刷新后的令牌与用户信息。
type AuthResult struct {
	AccessToken      string   `json:"access_token"`
	TokenType        string   `json:"token_type"`
	ExpiresIn        int64    `json:"expires_in"`
	RefreshToken     string   `json:"refresh_token"`
	RefreshExpiresIn int64    `json:"refresh_expires_in"`
	User             *Profile `json:"user"`
}

// SessionDTO 是活跃会话（设备 / IP / 时间）。
type SessionDTO struct {
	ID         uint64     `json:"id"`
	IP         string     `json:"ip"`
	IPLocation string     `json:"ip_location"`
	UserAgent  string     `json:"user_agent"`
	Current    bool       `json:"current"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
}

// QuotaItem 是某存储策略上的配额与用量；policy_id=0 且 is_system=true 表示系统分配空间汇总（全局池配额合并）。
type QuotaItem struct {
	PolicyID       uint64 `json:"policy_id"`
	PolicyName     string `json:"policy_name"`
	Driver         string `json:"driver"`
	QuotaBytes     int64  `json:"quota_bytes"`
	UsedBytes      int64  `json:"used_bytes"`
	AvailableBytes int64  `json:"available_bytes"`
	Unlimited      bool   `json:"unlimited"`
	IsSystem       bool   `json:"is_system"`
}

// QuotaSummary 是 GET /users/me/quota 的返回结构（总量 = 各启用策略之和，0 表示不限）。
type QuotaSummary struct {
	Items           []QuotaItem `json:"items"`
	TotalQuotaBytes int64       `json:"total_quota_bytes"`
	TotalUsedBytes  int64       `json:"total_used_bytes"`
	Unlimited       bool        `json:"unlimited"`
}

// RoleDTO 是管理端角色信息（含权限点与关联用户数）。
type RoleDTO struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	DisplayName string    `json:"display_name"`
	Description string    `json:"description"`
	IsBuiltin   bool      `json:"is_builtin"`
	Wildcard    bool      `json:"wildcard"`
	Permissions []string  `json:"permissions"`
	UserCount   int64     `json:"user_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// AdminUserDTO 是管理端用户列表项。
type AdminUserDTO struct {
	UserDTO
	Roles []RoleBrief `json:"roles"`
}

// WebDAVDeviceDTO 是 WebDAV 设备凭据的展示信息（不含密码哈希 / 明文凭据）。
type WebDAVDeviceDTO struct {
	ID             uint64     `json:"id"`
	Name           string     `json:"name"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	LastIP         string     `json:"last_ip"`
	LastIPLocation string     `json:"last_ip_location"`
	LastUserAgent  string     `json:"last_user_agent"`
	CreatedAt      time.Time  `json:"created_at"`
}

// WebDAVOverview 是 GET /users/me/webdav 的返回结构。
type WebDAVOverview struct {
	Enabled  bool              `json:"enabled"`
	Username string            `json:"username"`
	Path     string            `json:"path"`
	Devices  []WebDAVDeviceDTO `json:"devices"`
}

// WebDAVCreateResult 是创建设备凭据的返回结构：Password 仅在创建时返回一次。
type WebDAVCreateResult struct {
	Device   WebDAVDeviceDTO `json:"device"`
	Username string          `json:"username"`
	Password string          `json:"password"`
}

// PageResult 是分页列表的统一返回结构（docs/04 §1）。
type PageResult[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

// toUserDTO 将模型转换为对外 DTO；头像字段输出可直接用于 <img src> 的 URL。
func toUserDTO(u *model.User) UserDTO {
	email := ""
	if u.Email != nil {
		email = *u.Email
	}
	return UserDTO{
		ID:                  u.ID,
		Username:            u.Username,
		Email:               email,
		Nickname:            u.Nickname,
		Avatar:              avatarURL(u),
		Bio:                 u.Bio,
		Status:              u.Status,
		DefaultPolicyID:     u.DefaultPolicyID,
		Language:            u.Language,
		Theme:               u.Theme,
		DefaultView:         u.DefaultView,
		MustChangePassword:  u.MustChangePassword,
		TOTPEnabled:         u.TOTPEnabled,
		Email2FAEnabled:     u.Email2FAEnabled,
		WebDAVEnabled:       u.WebDAVEnabled,
		LastLoginAt:         u.LastLoginAt,
		LastLoginIP:         u.LastLoginIP,
		LastLoginIPLocation: ipLocationOrLookup(u.LastLoginIPLocation, u.LastLoginIP),
		CreatedAt:           u.CreatedAt,
		UpdatedAt:           u.UpdatedAt,
	}
}

// avatarURL 依据 users.avatar 中保存的文件键生成头像访问 URL（带版本参数避免缓存）。
func avatarURL(u *model.User) string {
	if u.Avatar == "" {
		return ""
	}
	version := u.Avatar
	if i := strings.LastIndex(version, "_"); i >= 0 {
		version = version[i+1:]
	}
	if i := strings.Index(version, "."); i >= 0 {
		version = version[:i]
	}
	return fmt.Sprintf("/api/v1/avatars/%d?v=%s", u.ID, version)
}
