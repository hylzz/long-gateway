package admin

import (
	"context"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// authenticate 校验 JWT，并读取 Redis 会话和数据库当前账号进行核对；不续签令牌，供身份验证和改密共用。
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

// Authenticate 校验 JWT、Redis 会话和数据库当前账号；依赖不可用时返回错误，不使用本地缓存放行。
func (s *AuthService) Authenticate(ctx context.Context, token string) (domain.Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	account, _, _, err := s.authenticate(ctx, token)
	return account.Identity, err
}

// AuthenticateAndRenew 验证身份，并在 JWT 临近过期时续签；宽限期内携带上一枚 JWT 的并发请求返回同一份新令牌信息。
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
		// 并发续签或退出可能已改变会话，必须核对 Redis 返回的最新会话是否仍匹配本次请求；不能重新创建已删除的 sid。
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

// AuthenticateAccess 验证登录身份，并检查首次改密状态是否允许执行当前操作。
// 改密请求不续签，因为修改成功后旧会话会失效。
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
		// 身份验证成功但操作因首次改密要求被拒时，仍返回已续签令牌，让 HTTP 层通过响应头交给客户端。
		return identity, renewed, expires, err
	}
	return identity, renewed, expires, nil
}
