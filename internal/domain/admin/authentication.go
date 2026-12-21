package admin

import "time"

// AuthAction 区分普通管理、本人资料和本人改密，用于检查首次改密限制，不用于授予 API 权限。
type AuthAction uint8

const (
	// AccessManagement 是受首次改密限制的普通管理操作。
	AccessManagement AuthAction = iota
	// AccessProfile 允许首次登录查看当前身份。
	AccessProfile
	// AccessPassword 允许首次改密，且不签发即将失效的续期凭证。
	AccessPassword
)

// CheckAccess 检查账号的首次改密状态是否允许执行当前操作；不检查角色的 API 权限。
func (i Identity) CheckAccess(action AuthAction) error {
	switch action {
	case AccessProfile, AccessPassword:
		return nil
	case AccessManagement:
		if i.MustChangePassword {
			return ErrPasswordRequired
		}
		return nil
	default:
		return ErrInvalid
	}
}

// CheckLogin 不泄露账号是否存在，密码验证失败与不可用账号均返回相同错误。
func (a Account) CheckLogin(passwordMatched bool) error {
	if !passwordMatched || !a.Active() {
		return ErrInvalid
	}
	return nil
}

// ConfirmLogin 在密码验证后复查账号是否仍启用，以及密码哈希、凭证版本和全局会话失效版本是否改变。
func (a Account) ConfirmLogin(verified Account) error {
	if !a.Active() || a.CredentialVersion != verified.CredentialVersion ||
		a.PasswordHash != verified.PasswordHash || a.SessionEpoch != verified.SessionEpoch {
		return ErrInvalid
	}
	return nil
}

// ValidatePasswordChange 保留密码原文，拒绝不合规或相同的新旧密码。
func ValidatePasswordChange(oldPassword, newPassword string) error {
	if !ValidLoginPassword(oldPassword) || !ValidNewPassword(newPassword) || oldPassword == newPassword {
		return ErrPassword
	}
	return nil
}

// CheckPasswordChange 在写事务内复查密码哈希、身份和安全版本；验证旧密码后若发生其他改密、角色变更或会话恢复操作，则拒绝修改。
func (a Account) CheckPasswordChange(expected Identity, oldHash string) error {
	if !a.Active() || a.PasswordHash != oldHash || a.ID != expected.ID ||
		a.RoleID != expected.RoleID || a.Scope != expected.Scope ||
		a.CredentialVersion != expected.CredentialVersion || a.SessionEpoch != expected.SessionEpoch ||
		a.AuthVersion != expected.AuthVersion || !sameID(a.TenantID, expected.TenantID) || !sameID(a.OrgID, expected.OrgID) {
		return ErrInvalid
	}
	return nil
}

// NewSession 生成一次登录的初始会话；时间与随机标识由应用层提供。
func NewSession(account Account, sid, jti string, now time.Time, tokenTTL, sessionTTL time.Duration) Session {
	return Session{UserID: account.ID, TenantID: account.TenantID, OrgID: account.OrgID,
		SID: sid, JTI: jti, CredentialVersion: account.CredentialVersion, SessionEpoch: account.SessionEpoch,
		IssuedAt: now, TokenIssuedAt: now, TokenExpiresAt: now.Add(tokenTTL), AbsoluteExpiresAt: now.Add(sessionTTL)}
}

// Claims 返回当前代会话凭证，不包含角色或客户范围。
func (s Session) Claims() Claims {
	return Claims{UserID: s.UserID, SID: s.SID, JTI: s.JTI, CredentialVersion: s.CredentialVersion,
		SessionEpoch: s.SessionEpoch, IssuedAt: s.TokenIssuedAt, ExpiresAt: s.TokenExpiresAt}
}

// CheckStoredIdentity 检查 Redis 会话的账号、sid、令牌标识、安全版本和时间是否完整；数据损坏返回不可用错误，不当作会话正常退出。
func (s Session) CheckStoredIdentity(userID, sid string) error {
	if s.UserID != userID || s.SID != sid || s.JTI == "" || s.CredentialVersion < 1 || s.SessionEpoch < 1 ||
		s.IssuedAt.IsZero() || s.TokenIssuedAt.IsZero() || s.TokenExpiresAt.IsZero() || s.AbsoluteExpiresAt.IsZero() {
		return ErrUnavailable
	}
	return nil
}

// NeedsRenewal 判断当前 JWT 是否已进入续签窗口且会话仍可延长令牌有效期；上一枚 JWT 不触发再次续签。
func (s Session) NeedsRenewal(claims Claims, now time.Time, renewBefore time.Duration) bool {
	return claims.JTI == s.JTI && claims.ExpiresAt.Sub(now) <= renewBefore && s.TokenExpiresAt.Before(s.AbsoluteExpiresAt)
}

// Renew 返回带新 JWT 标识的会话副本，并为旧 JWT 保留最长 30 秒宽限；新令牌和宽限期均不能超过各自的截止时间。
func (s Session) Renew(jti string, now time.Time, tokenTTL time.Duration) Session {
	const previousTokenGrace = 30 * time.Second
	next := s
	next.PreviousJTI, next.PreviousIssuedAt, next.PreviousExpiresAt = s.JTI, s.TokenIssuedAt, s.TokenExpiresAt
	next.PreviousValidUntil = earlier(now.Add(previousTokenGrace), s.TokenExpiresAt)
	next.JTI, next.TokenIssuedAt = jti, now
	next.TokenExpiresAt = earlier(now.Add(tokenTTL), s.AbsoluteExpiresAt)
	return next
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
