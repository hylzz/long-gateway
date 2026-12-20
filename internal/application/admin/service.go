// Package admin 编排管理员登录与在线身份查询。
package admin

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const maxConcurrentLogins = 16

// Service 通过注入的存储和凭证实现登录；并发登录验证最多 16 个，其余快速拒绝。
type Service struct {
	repo       domain.Repository
	sessions   domain.Sessions
	tokens     domain.Tokens
	passwords  domain.Passwords
	tokenTTL   time.Duration
	sessionTTL time.Duration
	loginSlots chan struct{}
}

// New 创建认证用例；TTL 必须先由装配层验证为正数且 token 不长于会话。
func New(repo domain.Repository, sessions domain.Sessions, tokens domain.Tokens, passwords domain.Passwords, tokenTTL, sessionTTL time.Duration) *Service {
	return &Service{repo: repo, sessions: sessions, tokens: tokens, passwords: passwords,
		tokenTTL: tokenTTL, sessionTTL: sessionTTL, loginSlots: make(chan struct{}, maxConcurrentLogins)}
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
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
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
		IssuedAt: now, TokenExpiresAt: claims.ExpiresAt, AbsoluteExpiresAt: now.Add(s.sessionTTL)}
	if err := s.sessions.Create(ctx, session); err != nil {
		return "", time.Time{}, err
	}
	return token, claims.ExpiresAt, nil
}

// Authenticate 校验 JWT、Redis 和 PostgreSQL 当前状态，不用过期缓存降级放行。
func (s *Service) Authenticate(ctx context.Context, token string) (domain.Identity, error) {
	if s == nil {
		return domain.Identity{}, domain.ErrUnavailable
	}
	claims, err := s.tokens.Parse(token)
	if err != nil {
		return domain.Identity{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	session, err := s.sessions.Get(ctx, claims.UserID, claims.SID)
	if err != nil {
		return domain.Identity{}, err
	}
	account, err := s.repo.ByID(ctx, claims.UserID)
	if err != nil {
		return domain.Identity{}, err
	}
	if !session.Matches(claims, account, time.Now()) {
		return domain.Identity{}, domain.ErrInvalid
	}
	return account.Identity, nil
}
