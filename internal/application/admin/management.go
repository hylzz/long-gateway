package admin

import (
	"context"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// Management 编排管理输入校验及有界密码哈希；权限与写入在持久事务中共同确认。
type Management struct {
	repo      domain.ManagementRepository
	passwords domain.Passwords
	slots     chan struct{}
}

// NewManagement 注入管理事务与成熟密码实现，不持有可过期的权限缓存。
func NewManagement(repo domain.ManagementRepository, passwords domain.Passwords) *Management {
	return &Management{repo: repo, passwords: passwords, slots: make(chan struct{}, maxConcurrentPasswordChecks)}
}

// Execute 执行一个受保护管理用例；创建密码在进入写事务前哈希且不修改调用方输入。
func (m *Management) Execute(ctx context.Context, actor domain.Identity, command domain.Command) (any, error) {
	if m == nil {
		return nil, domain.ErrUnavailable
	}
	if err := command.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if command.Operation == domain.CreateUser {
		select {
		case m.slots <- struct{}{}:
			defer func() { <-m.slots }()
		default:
			return nil, domain.ErrBusy
		}
		input := *command.NewUser
		hash, err := m.passwords.Hash(input.Password)
		if err != nil {
			return nil, domain.ErrUnavailable
		}
		input.PasswordHash, input.Password = hash, ""
		command.NewUser = &input
	}
	return m.repo.Execute(ctx, actor, command)
}
