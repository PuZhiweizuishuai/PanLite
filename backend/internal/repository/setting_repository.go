package repository

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"panlite/internal/model"
)

// SettingRepository 系统设置（settings）数据访问；value 以 JSON 文本存储。
type SettingRepository struct {
	db *gorm.DB
}

// GetRaw 读取设置原始 JSON 文本。
func (r *SettingRepository) GetRaw(ctx context.Context, key string) (string, bool, error) {
	var s model.Setting
	// 使用结构体条件由 GORM 按数据库方言引用保留字列 "key"（SQLite/MySQL/PG 通用）
	err := r.db.WithContext(ctx).Where(&model.Setting{Key: key}).First(&s).Error
	if err != nil {
		if IsNotFound(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return s.Value, true, nil
}

// Exists 判断设置键是否存在。
func (r *SettingRepository) Exists(ctx context.Context, key string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&model.Setting{}).Where(&model.Setting{Key: key}).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// SetRaw 写入（或覆盖）原始 JSON 文本。
func (r *SettingRepository) SetRaw(ctx context.Context, key, group, value string) error {
	s := model.Setting{Key: key, Value: value, Group: group, UpdatedAt: time.Now()}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}},
		DoUpdates: clause.Assignments(map[string]any{
			"value":      value,
			"group":      group,
			"updated_at": time.Now(),
		}),
	}).Create(&s).Error
}

// GetString 读取字符串设置。
func (r *SettingRepository) GetString(ctx context.Context, key string) (string, bool, error) {
	raw, ok, err := r.GetRaw(ctx, key)
	if err != nil || !ok {
		return "", ok, err
	}
	var v string
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetString 写入字符串设置。
func (r *SettingRepository) SetString(ctx context.Context, key, group, value string) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return r.SetRaw(ctx, key, group, string(b))
}

// GetInt64 读取整数设置。
func (r *SettingRepository) GetInt64(ctx context.Context, key string) (int64, bool, error) {
	raw, ok, err := r.GetRaw(ctx, key)
	if err != nil || !ok {
		return 0, ok, err
	}
	var v int64
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return 0, false, err
	}
	return v, true, nil
}

// SetInt64 写入整数设置。
func (r *SettingRepository) SetInt64(ctx context.Context, key, group string, value int64) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return r.SetRaw(ctx, key, group, string(b))
}
