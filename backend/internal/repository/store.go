package repository

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// Store 聚合各 Repository，并支持在同一事务中构造事务版 Store。
type Store struct {
	db *gorm.DB

	Users       *UserRepository
	Roles       *RoleRepository
	Tokens      *TokenRepository
	Quotas      *QuotaRepository
	Policies    *PolicyRepository
	Settings    *SettingRepository
	Logs        *LogRepository
	Files       *FileRepository
	Uploads     *UploadRepository
	Tasks       *TaskRepository
	Tags        *TagRepository
	Shares      *ShareRepository
	Notes       *NoteRepository
	Privacy     *PrivacyRepository
	InviteCodes *InviteCodeRepository
	WebDAV      *WebDAVRepository
	Chat        *ChatRepository
	Transfers   *TransferRepository
}

// NewStore 创建 Repository 聚合。
func NewStore(db *gorm.DB) *Store {
	return &Store{
		db:          db,
		Users:       &UserRepository{db: db},
		Roles:       &RoleRepository{db: db},
		Tokens:      &TokenRepository{db: db},
		Quotas:      &QuotaRepository{db: db},
		Policies:    &PolicyRepository{db: db},
		Settings:    &SettingRepository{db: db},
		Logs:        &LogRepository{db: db},
		Files:       &FileRepository{db: db},
		Uploads:     &UploadRepository{db: db},
		Tasks:       &TaskRepository{db: db},
		Tags:        &TagRepository{db: db},
		Shares:      &ShareRepository{db: db},
		Notes:       &NoteRepository{db: db},
		Privacy:     &PrivacyRepository{db: db},
		InviteCodes: &InviteCodeRepository{db: db},
		WebDAV:      &WebDAVRepository{db: db},
		Chat:        &ChatRepository{db: db},
		Transfers:   &TransferRepository{db: db},
	}
}

// DB 返回底层 GORM 实例（仅供需要复杂查询的 service 使用）。
func (s *Store) DB() *gorm.DB { return s.db }

// Transaction 在事务中执行 fn；fn 内应使用传入的事务版 Store。
func (s *Store) Transaction(ctx context.Context, fn func(tx *Store) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(NewStore(tx))
	})
}

// IsNotFound 判断是否 GORM 记录不存在错误。
func IsNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}
