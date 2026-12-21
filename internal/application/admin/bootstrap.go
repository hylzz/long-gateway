package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// BootstrapAdmin 在初始管理员不存在时创建账号和必要的内置角色；已有账号保持原状。
// 密码哈希在加锁前计算，加锁后再次检查账号是否存在，避免多个实例重复创建。
func BootstrapAdmin(ctx context.Context, repo domain.Repository, passwords domain.Passwords, username, password string) error {
	if !domain.ValidUsername(username) {
		return fmt.Errorf("admin.bootstrap-username must be a lowercase login identifier of 3 to 64 characters")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	exists, err := repo.ExistsUsername(ctx, username)
	if err != nil || exists {
		return err
	}
	if !domain.ValidNewPassword(password) {
		return fmt.Errorf("bootstrap password must contain 12 to 72 bytes")
	}
	hash, err := passwords.Hash(password)
	if err != nil {
		return err
	}
	return repo.WithinIdentityTransaction(ctx, func(store domain.IdentityStore) error {
		exists, err := store.ExistsUsername(ctx, username)
		if err != nil || exists {
			return err
		}
		role, err := store.RoleByCode(ctx, domain.BootstrapRoleCode)
		if errors.Is(err, domain.ErrNotFound) {
			role, err = store.InsertRole(ctx, domain.BootstrapRole(uuid.NewString()))
		}
		if err != nil {
			return err
		}
		if err = domain.CheckBootstrapRole(role); err != nil {
			return err
		}
		account := domain.BootstrapAccount(uuid.NewString(), username, hash, role)
		if err = store.InsertAccount(ctx, account); err != nil {
			return err
		}
		return store.AdvanceAuthorization(ctx)
	})
}

// InvalidateSessions 递增数据库中的 session_epoch，使此前签发的全部登录会话失效。
// 调用前必须停止所有实例的登录及认证流量；本函数不会自动停流量，也不会清空 Redis。
func InvalidateSessions(ctx context.Context, store domain.SessionEpochStore) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return store.AdvanceSessionEpoch(ctx)
}
