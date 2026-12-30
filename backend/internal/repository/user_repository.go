package repository

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// UserRepository 用户与用户-角色关联的数据访问。
type UserRepository struct {
	db *gorm.DB
}

// Create 新增用户。
func (r *UserRepository) Create(ctx context.Context, u *model.User) error {
	return r.db.WithContext(ctx).Create(u).Error
}

// FindByID 按主键查询用户（不含软删除）。
func (r *UserRepository) FindByID(ctx context.Context, id uint64) (*model.User, error) {
	var u model.User
	if err := r.db.WithContext(ctx).First(&u, id).Error; err != nil {
		return nil, err
	}
	return &u, nil
}

// FindByUsername 按用户名（忽略大小写）查询用户。
func (r *UserRepository) FindByUsername(ctx context.Context, username string) (*model.User, error) {
	var u model.User
	err := r.db.WithContext(ctx).Where("LOWER(username) = ?", strings.ToLower(strings.TrimSpace(username))).First(&u).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// FindByLogin 按用户名或邮箱（忽略大小写）查询用户。
func (r *UserRepository) FindByLogin(ctx context.Context, login string) (*model.User, error) {
	login = strings.ToLower(strings.TrimSpace(login))
	var u model.User
	err := r.db.WithContext(ctx).
		Where("LOWER(username) = ? OR LOWER(email) = ?", login, login).
		First(&u).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// ExistsUsername 判断用户名是否已被占用（含软删除记录，与唯一索引保持一致）。
func (r *UserRepository) ExistsUsername(ctx context.Context, username string, excludeID uint64) (bool, error) {
	q := r.db.WithContext(ctx).Unscoped().Model(&model.User{}).
		Where("LOWER(username) = ?", strings.ToLower(strings.TrimSpace(username)))
	if excludeID > 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ExistsEmail 判断邮箱是否已被占用（含软删除记录）。
func (r *UserRepository) ExistsEmail(ctx context.Context, email string, excludeID uint64) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false, nil
	}
	q := r.db.WithContext(ctx).Unscoped().Model(&model.User{}).
		Where("LOWER(email) = ?", email)
	if excludeID > 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Update 保存用户的全部字段。
func (r *UserRepository) Update(ctx context.Context, u *model.User) error {
	u.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(u).Error
}

// UpdateFields 局部更新用户字段（自动维护 updated_at）。
func (r *UserRepository) UpdateFields(ctx context.Context, id uint64, fields map[string]any) error {
	if fields == nil {
		fields = map[string]any{}
	}
	if _, ok := fields["updated_at"]; !ok {
		fields["updated_at"] = time.Now()
	}
	return r.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", id).Updates(fields).Error
}

// SoftDelete 软删除用户。
func (r *UserRepository) SoftDelete(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", id).Delete(&model.UserRole{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.User{}, id).Error
	})
}

// ListParams 用户列表查询条件。
type ListParams struct {
	Keyword  string
	Status   string
	Page     int
	PageSize int
}

// List 分页查询用户。
func (r *UserRepository) List(ctx context.Context, p ListParams) ([]model.User, int64, error) {
	base := r.db.WithContext(ctx).Model(&model.User{})
	if kw := strings.ToLower(strings.TrimSpace(p.Keyword)); kw != "" {
		like := "%" + kw + "%"
		base = base.Where("(LOWER(username) LIKE ? OR LOWER(nickname) LIKE ? OR LOWER(COALESCE(email, '')) LIKE ?)", like, like, like)
	}
	if p.Status != "" {
		base = base.Where("status = ?", p.Status)
	}
	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var users []model.User
	if err := base.Session(&gorm.Session{}).
		Order("id ASC").
		Offset((p.Page - 1) * p.PageSize).
		Limit(p.PageSize).
		Find(&users).Error; err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// GetRolesForUser 查询用户关联的角色。
func (r *UserRepository) GetRolesForUser(ctx context.Context, userID uint64) ([]model.Role, error) {
	var roles []model.Role
	err := r.db.WithContext(ctx).
		Table("roles").
		Select("roles.*").
		Joins("JOIN user_roles ON user_roles.role_id = roles.id").
		Where("user_roles.user_id = ?", userID).
		Order("roles.id ASC").
		Find(&roles).Error
	if err != nil {
		return nil, err
	}
	return roles, nil
}

// GetRoleNamesForUser 查询用户角色名列表。
func (r *UserRepository) GetRoleNamesForUser(ctx context.Context, userID uint64) ([]string, error) {
	var names []string
	err := r.db.WithContext(ctx).
		Table("roles").
		Select("roles.name").
		Joins("JOIN user_roles ON user_roles.role_id = roles.id").
		Where("user_roles.user_id = ?", userID).
		Order("roles.id ASC").
		Pluck("roles.name", &names).Error
	if err != nil {
		return nil, err
	}
	return names, nil
}

// SetUserRoles 覆盖用户角色关联（user_roles 表）。
func (r *UserRepository) SetUserRoles(ctx context.Context, userID uint64, roleIDs []uint64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&model.UserRole{}).Error; err != nil {
			return err
		}
		for _, roleID := range roleIDs {
			ur := model.UserRole{UserID: userID, RoleID: roleID}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ur).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// AddUserRole 追加用户角色关联（幂等）。
func (r *UserRepository) AddUserRole(ctx context.Context, userID, roleID uint64) error {
	ur := model.UserRole{UserID: userID, RoleID: roleID}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&ur).Error
}

// CountUsersWithRole 统计拥有指定角色的未删除用户数（可排除某个用户）。
func (r *UserRepository) CountUsersWithRole(ctx context.Context, roleName string, excludeUserID uint64) (int64, error) {
	q := r.db.WithContext(ctx).
		Table("users").
		Joins("JOIN user_roles ON user_roles.user_id = users.id").
		Joins("JOIN roles ON roles.id = user_roles.role_id").
		Where("users.deleted_at IS NULL AND roles.name = ?", roleName)
	if excludeUserID > 0 {
		q = q.Where("users.id <> ?", excludeUserID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

// ListAllUserRoles 返回全部用户-角色关联（启动时同步 Casbin g 规则）。
func (r *UserRepository) ListAllUserRoles(ctx context.Context) ([]model.UserRole, error) {
	var list []model.UserRole
	if err := r.db.WithContext(ctx).Find(&list).Error; err != nil {
		return nil, err
	}
	return list, nil
}

// CountByStatus 按状态统计未删除用户数（仪表盘用）。
func (r *UserRepository) CountByStatus(ctx context.Context) (map[string]int64, error) {
	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&model.User{}).
		Select("status, COUNT(*) AS count").
		Group("status").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, r2 := range rows {
		out[r2.Status] = r2.Count
	}
	return out, nil
}

// CountCreatedSince 统计某时间之后注册的用户数。
func (r *UserRepository) CountCreatedSince(ctx context.Context, since time.Time) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.User{}).
		Where("created_at >= ?", since).
		Count(&count).Error
	return count, err
}

// RecentLogins 返回最近登录的用户（按 last_login_at 倒序，空记录排除）。
func (r *UserRepository) RecentLogins(ctx context.Context, limit int) ([]model.User, error) {
	var users []model.User
	err := r.db.WithContext(ctx).Model(&model.User{}).
		Where("last_login_at IS NOT NULL").
		Order("last_login_at DESC").
		Limit(limit).
		Find(&users).Error
	return users, err
}
