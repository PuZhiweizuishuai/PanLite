package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"panlite/internal/model"
)

// RoleRepository 角色表数据访问（Casbin 策略另行由 auth.RBAC 管理）。
type RoleRepository struct {
	db *gorm.DB
}

// List 返回全部角色（按 id 升序）。
func (r *RoleRepository) List(ctx context.Context) ([]model.Role, error) {
	var roles []model.Role
	if err := r.db.WithContext(ctx).Order("id ASC").Find(&roles).Error; err != nil {
		return nil, err
	}
	return roles, nil
}

// FindByID 按主键查询角色。
func (r *RoleRepository) FindByID(ctx context.Context, id uint64) (*model.Role, error) {
	var role model.Role
	if err := r.db.WithContext(ctx).First(&role, id).Error; err != nil {
		return nil, err
	}
	return &role, nil
}

// FindByName 按名称查询角色（忽略大小写）。
func (r *RoleRepository) FindByName(ctx context.Context, name string) (*model.Role, error) {
	var role model.Role
	if err := r.db.WithContext(ctx).Where("LOWER(name) = ?", strings.ToLower(strings.TrimSpace(name))).First(&role).Error; err != nil {
		return nil, err
	}
	return &role, nil
}

// FindByNames 按名称批量查询角色；若有不存在的名称返回错误。
func (r *RoleRepository) FindByNames(ctx context.Context, names []string) ([]model.Role, error) {
	if len(names) == 0 {
		return []model.Role{}, nil
	}
	var roles []model.Role
	if err := r.db.WithContext(ctx).Where("name IN ?", names).Order("id ASC").Find(&roles).Error; err != nil {
		return nil, err
	}
	if len(roles) != len(names) {
		// 名称可能重复，去重后比较
		want := make(map[string]struct{}, len(names))
		for _, n := range names {
			want[strings.ToLower(strings.TrimSpace(n))] = struct{}{}
		}
		got := make(map[string]struct{}, len(roles))
		for _, role := range roles {
			got[strings.ToLower(role.Name)] = struct{}{}
		}
		for n := range want {
			if _, ok := got[n]; !ok {
				return nil, errors.New("角色不存在: " + n)
			}
		}
	}
	return roles, nil
}

// Create 新增角色。
func (r *RoleRepository) Create(ctx context.Context, role *model.Role) error {
	return r.db.WithContext(ctx).Create(role).Error
}

// Update 保存角色。
func (r *RoleRepository) Update(ctx context.Context, role *model.Role) error {
	role.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(role).Error
}

// Delete 删除角色（物理删除；调用前须确认无用户关联且非内置角色）。
func (r *RoleRepository) Delete(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Delete(&model.Role{}, id).Error
}

// CountUsers 统计关联到该角色的用户数。
func (r *RoleRepository) CountUsers(ctx context.Context, roleID uint64) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&model.UserRole{}).Where("role_id = ?", roleID).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// ListUsersByRoleID 返回拥有该角色的未删除用户（用于角色详情展示）。
func (r *RoleRepository) ListUsersByRoleID(ctx context.Context, roleID uint64) ([]model.User, error) {
	var users []model.User
	err := r.db.WithContext(ctx).
		Table("users").
		Select("users.*").
		Joins("JOIN user_roles ON user_roles.user_id = users.id").
		Where("user_roles.role_id = ? AND users.deleted_at IS NULL", roleID).
		Order("users.id ASC").
		Find(&users).Error
	if err != nil {
		return nil, err
	}
	return users, nil
}
