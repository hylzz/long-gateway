// Package admin 编排管理员登录、会话续签、退出和密码变更。
package admin

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const (
	maxConcurrentPasswordChecks = 16
	previousTokenGrace          = 30 * time.Second
)

// Service 编排在线认证；登录与改密共享 16 个密码计算名额，超限快速拒绝。
type Service struct {
	repo          domain.Repository
	sessions      domain.Sessions
	tokens        domain.Tokens
	passwords     domain.Passwords
	tokenTTL      time.Duration
	sessionTTL    time.Duration
	renewBefore   time.Duration
	passwordSlots chan struct{}
}

// New 创建认证用例；装配层须保证 TTL 为正整数秒、token 不长于会话、续签窗口小于 token TTL。
func New(repo domain.Repository, sessions domain.Sessions, tokens domain.Tokens, passwords domain.Passwords, tokenTTL, sessionTTL, renewBefore time.Duration) *Service {
	return &Service{repo: repo, sessions: sessions, tokens: tokens, passwords: passwords,
		tokenTTL: tokenTTL, sessionTTL: sessionTTL, renewBefore: renewBefore, passwordSlots: make(chan struct{}, maxConcurrentPasswordChecks)}
}

// Login 验证密码后复查账号，先持久化在线会话，最后才返回 JWT。
func (s *Service) Login(ctx context.Context, username, password string) (string, time.Time, error) {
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
	if err != nil || !matched || !account.Active() {
		return "", time.Time{}, domain.ErrInvalid
	}
	current, err := s.repo.ByID(ctx, account.ID)
	if err != nil {
		return "", time.Time{}, err
	}
	if !current.Active() || current.CredentialVersion != account.CredentialVersion ||
		current.PasswordHash != account.PasswordHash || current.SessionEpoch != account.SessionEpoch {
		return "", time.Time{}, domain.ErrInvalid
	}
	now := time.Now().UTC().Truncate(time.Second)
	claims := domain.Claims{UserID: current.ID, SID: uuid.NewString(), JTI: uuid.NewString(),
		CredentialVersion: current.CredentialVersion, SessionEpoch: current.SessionEpoch,
		IssuedAt: now, ExpiresAt: now.Add(s.tokenTTL)}
	token, err := s.tokens.Sign(claims)
	if err != nil {
		return "", time.Time{}, domain.ErrUnavailable
	}
	session := domain.Session{UserID: current.ID, TenantID: current.TenantID, OrgID: current.OrgID,
		SID: claims.SID, JTI: claims.JTI, CredentialVersion: claims.CredentialVersion, SessionEpoch: claims.SessionEpoch,
		IssuedAt: now, TokenIssuedAt: now, TokenExpiresAt: claims.ExpiresAt, AbsoluteExpiresAt: now.Add(s.sessionTTL)}
	if err := s.sessions.Create(ctx, session); err != nil {
		return "", time.Time{}, err
	}
	return token, claims.ExpiresAt, nil
}

// authenticate 读取在线事实，不产生续签副作用，供改密和普通认证共用。
func (s *Service) authenticate(ctx context.Context, token string) (domain.Account, domain.Session, domain.Claims, error) {
	if s == nil {
		return domain.Account{}, domain.Session{}, domain.Claims{}, domain.ErrUnavailable
	}
	claims, err := s.tokens.Parse(token)
	if err != nil {
		return domain.Account{}, domain.Session{}, claims, err
	}
	session, err := s.sessions.Get(ctx, claims.UserID, claims.SID)
	if err != nil {
		return domain.Account{}, session, claims, err
	}
	account, err := s.repo.ByID(ctx, claims.UserID)
	if err == nil && !session.Matches(claims, account, time.Now()) {
		err = domain.ErrInvalid
	}
	return account, session, claims, err
}

// Authenticate 校验 JWT、Redis 和 PostgreSQL 当前状态，不用过期缓存降级放行。
func (s *Service) Authenticate(ctx context.Context, token string) (domain.Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, _, _, err := s.authenticate(ctx, token)
	return account.Identity, err
}

// AuthenticateAndRenew 在临期时仅推进一代；上一代并发请求复用相同的当前 claims。
func (s *Service) AuthenticateAndRenew(ctx context.Context, token string) (domain.Identity, string, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, session, claims, err := s.authenticate(ctx, token)
	if err != nil {
		return domain.Identity{}, "", time.Time{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	if claims.JTI == session.JTI && (claims.ExpiresAt.Sub(now) > s.renewBefore || !session.TokenExpiresAt.Before(session.AbsoluteExpiresAt)) {
		return account.Identity, "", time.Time{}, nil
	}
	if claims.JTI == session.JTI {
		next := session
		next.PreviousJTI, next.PreviousIssuedAt, next.PreviousExpiresAt = session.JTI, session.TokenIssuedAt, session.TokenExpiresAt
		next.PreviousValidUntil = minTime(now.Add(previousTokenGrace), session.TokenExpiresAt)
		next.JTI, next.TokenIssuedAt = uuid.NewString(), now
		next.TokenExpiresAt = minTime(now.Add(s.tokenTTL), session.AbsoluteExpiresAt)
		session, err = s.sessions.Rotate(ctx, session, next)
		if err != nil {
			return domain.Identity{}, "", time.Time{}, err
		}
		// CAS 竞争或登出发生后必须重新核对胜者；不得接受无关会话或重新创建 sid。
		if !session.Matches(claims, account, time.Now()) {
			return domain.Identity{}, "", time.Time{}, domain.ErrInvalid
		}
	}
	current := domain.Claims{UserID: session.UserID, SID: session.SID, JTI: session.JTI,
		CredentialVersion: session.CredentialVersion, SessionEpoch: session.SessionEpoch,
		IssuedAt: session.TokenIssuedAt, ExpiresAt: session.TokenExpiresAt}
	raw, err := s.tokens.Sign(current)
	if err != nil {
		return domain.Identity{}, "", time.Time{}, domain.ErrUnavailable
	}
	return account.Identity, raw, current.ExpiresAt, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Logout 验签后幂等删除当前 sid；不存在也成功，Redis 故障不能假报撤销。
func (s *Service) Logout(ctx context.Context, token string) error {
	if s == nil {
		return domain.ErrUnavailable
	}
	claims, err := s.tokens.Parse(token)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return s.sessions.Delete(ctx, claims.UserID, claims.SID)
}

// ChangePassword 先提交持久凭证版本和审计，再尽力清理当前会话；成功后必须重新登录。
func (s *Service) ChangePassword(ctx context.Context, token, oldPassword, newPassword, requestID string) error {
	if s == nil {
		return domain.ErrUnavailable
	}
	if !domain.ValidLoginPassword(oldPassword) || !domain.ValidNewPassword(newPassword) || oldPassword == newPassword {
		return domain.ErrPassword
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
	// 哈希在事务外计算；持久层在锁内复查身份与原哈希，防止两个并发改密都成功。
	if err := s.repo.ChangePassword(ctx, account.Identity, account.PasswordHash, hash, requestID); err != nil {
		return err
	}
	// PG 已提交，不因清理失败伪装回滚；其他 sid 依靠在线凭证版本立即失效。
	_ = s.sessions.Delete(ctx, claims.UserID, claims.SID)
	return nil
}
