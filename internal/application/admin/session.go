package admin

import (
	"context"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// authenticate 读取在线事实，不产生续签副作用，供改密和普通认证共用。
func (s *AuthService) authenticate(ctx context.Context, token string) (domain.Account, domain.Session, domain.Claims, error) {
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
func (s *AuthService) Authenticate(ctx context.Context, token string) (domain.Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, _, _, err := s.authenticate(ctx, token)
	return account.Identity, err
}

// AuthenticateAndRenew 在临期时仅推进一代；上一代并发请求复用相同的当前 claims。
func (s *AuthService) AuthenticateAndRenew(ctx context.Context, token string) (domain.Identity, string, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, session, claims, err := s.authenticate(ctx, token)
	if err != nil {
		return domain.Identity{}, "", time.Time{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	if claims.JTI == session.JTI {
		if !session.NeedsRenewal(claims, now, s.renewBefore) {
			return account.Identity, "", time.Time{}, nil
		}
		next := session.Renew(uuid.NewString(), now, s.tokenTTL)
		session, err = s.sessions.Rotate(ctx, session, next)
		if err != nil {
			return domain.Identity{}, "", time.Time{}, err
		}
		// CAS 竞争或登出发生后必须重新核对胜者；不得接受无关会话或重新创建 sid。
		if !session.Matches(claims, account, time.Now()) {
			return domain.Identity{}, "", time.Time{}, domain.ErrInvalid
		}
	}
	current := session.Claims()
	raw, err := s.tokens.Sign(current)
	if err != nil {
		return domain.Identity{}, "", time.Time{}, domain.ErrUnavailable
	}
	return account.Identity, raw, current.ExpiresAt, nil
}

// Logout 验签后幂等删除当前 sid；不存在也成功，Redis 故障不能假报撤销。
func (s *AuthService) Logout(ctx context.Context, token string) error {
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

// AuthenticateAccess 编排入口认证与领域准入检查；改密入口不续签将被本次操作失效的凭证。
func (s *AuthService) AuthenticateAccess(ctx context.Context, token string, action domain.AuthAction) (domain.Identity, string, time.Time, error) {
	var identity domain.Identity
	var renewed string
	var expires time.Time
	var err error
	if action == domain.AccessPassword {
		identity, err = s.Authenticate(ctx, token)
	} else {
		identity, renewed, expires, err = s.AuthenticateAndRenew(ctx, token)
	}
	if err != nil {
		return domain.Identity{}, "", time.Time{}, err
	}
	if err = identity.CheckAccess(action); err != nil {
		// 认证已成功但用例准入被拒时，仍返回本次已续签的凭证供协议层交付。
		return identity, renewed, expires, err
	}
	return identity, renewed, expires, nil
}
