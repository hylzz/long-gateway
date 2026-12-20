package admin

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// Login 验证密码后复查账号，先持久化在线会话，最后才返回 JWT。
func (s *AuthService) Login(ctx context.Context, username, password string) (string, time.Time, error) {
	if s == nil {
		return "", time.Time{}, domain.ErrUnavailable
	}
	if !domain.ValidUsername(username) || !domain.ValidLoginPassword(password) {
		return "", time.Time{}, domain.ErrInvalid
	}
	select {
	case s.passwordSlots <- struct{}{}:
		defer func() { <-s.passwordSlots }()
	default:
		return "", time.Time{}, domain.ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, err := s.repo.ByUsername(ctx, username)
	if err != nil && !errors.Is(err, domain.ErrInvalid) {
		return "", time.Time{}, err
	}
	// 不存在与密码错误走相同密码验证路径，不暴露账号存在性。
	matched := s.passwords.Verify(account.PasswordHash, password)
	if err != nil {
		return "", time.Time{}, domain.ErrInvalid
	}
	if err = account.CheckLogin(matched); err != nil {
		return "", time.Time{}, err
	}
	current, err := s.repo.ByID(ctx, account.ID)
	if err != nil {
		return "", time.Time{}, err
	}
	if err = current.ConfirmLogin(account); err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	session := domain.NewSession(current, uuid.NewString(), uuid.NewString(), now, s.tokenTTL, s.sessionTTL)
	claims := session.Claims()
	token, err := s.tokens.Sign(claims)
	if err != nil {
		return "", time.Time{}, domain.ErrUnavailable
	}
	if err := s.sessions.Create(ctx, session); err != nil {
		return "", time.Time{}, err
	}
	return token, claims.ExpiresAt, nil
}
