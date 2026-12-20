package admin

import (
	"context"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// ChangePassword 先提交持久凭证版本和审计，再尽力清理当前会话；成功后必须重新登录。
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
	// 哈希在事务外计算；应用层在同一授权事务中组织复查、变更与安全审计。
	if err := s.changePassword(ctx, account, hash, requestID); err != nil {
		return err
	}
	// PG 已提交，不因清理失败伪装回滚；其他 sid 依靠在线凭证版本立即失效。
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
