package admin

import (
	"context"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// ChangePassword 在同一事务中修改密码、更新凭证版本并记录审计，提交后再尝试删除当前 Redis 会话；成功后须重新登录。
func (s *AuthService) ChangePassword(ctx context.Context, token, oldPassword, newPassword, requestID string) error {
	if s == nil {
		return domain.ErrUnavailable
	}
	if err := domain.ValidatePasswordChange(oldPassword, newPassword); err != nil {
		return err
	}
	select {
	case s.passwordSlots <- struct{}{}:
		defer func() { <-s.passwordSlots }()
	default:
		return domain.ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, _, claims, err := s.authenticate(ctx, token)
	if err != nil {
		return err
	}
	if !s.passwords.Verify(account.PasswordHash, oldPassword) {
		return domain.ErrPassword
	}
	hash, err := s.passwords.Hash(newPassword)
	if err != nil {
		return domain.ErrUnavailable
	}
	// 在事务外计算密码哈希，避免长时间占用数据库锁；事务内再确认密码哈希和身份未改变，保存新密码并写审计。
	if err := s.changePassword(ctx, account, hash, requestID); err != nil {
		return err
	}
	// 数据库已提交，即使 Redis 删除失败也不能声称改密失败；所有旧会话会因凭证版本不匹配而被拒绝。
	_ = s.sessions.Delete(ctx, claims.UserID, claims.SID)
	return nil
}

func (s *AuthService) changePassword(ctx context.Context, expected domain.Account, hash, requestID string) error {
	return s.repo.WithinIdentityTransaction(ctx, func(store domain.IdentityStore) error {
		current, err := store.Account(ctx, expected.ID)
		if err != nil {
			return err
		}
		if err = current.CheckPasswordChange(expected.Identity, expected.PasswordHash); err != nil {
			return err
		}
		if err = store.UpdatePassword(ctx, current.ID, hash); err != nil {
			return err
		}
		if err = store.AdvanceAuthorization(ctx); err != nil {
			return err
		}
		return store.AppendAudit(ctx, domain.AuditEvent{
			Actor: current.Identity, RequestID: requestID, Action: "admin.password_changed",
			ResourceType: "admin_user", ResourceID: current.ID, TenantID: current.TenantID, OrgID: current.OrgID,
			Before: map[string]bool{"must_change_password": current.MustChangePassword},
			After:  map[string]bool{"must_change_password": false},
		})
	})
}
