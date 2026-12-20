package admin

import "time"

// AuthAction 描述认证后的用例类别，不依赖 HTTP 路径或方法。
type AuthAction uint8

const (
	// AccessManagement 是受首次改密限制的普通管理操作。
	AccessManagement AuthAction = iota
	// AccessProfile 允许首次登录查看当前身份。
	AccessProfile
	// AccessPassword 允许首次改密，且不签发即将失效的续期凭证。
	AccessPassword
)

// CheckAccess 根据账号当前状态决定能否进入指定用例。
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

// ConfirmLogin 确认密码计算期间持久凭证及登录代际没有变化。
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

// CheckPasswordChange 在写事务内验证原凭证和身份，防止并发改密、授权变动或恢复越过校验。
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

// CheckStoredIdentity 拒绝归属不符或缺少必要元数据的持久会话，不能将损坏数据当成正常退出。
func (s Session) CheckStoredIdentity(userID, sid string) error {
	if s.UserID != userID || s.SID != sid || s.JTI == "" || s.CredentialVersion < 1 || s.SessionEpoch < 1 ||
		s.IssuedAt.IsZero() || s.TokenIssuedAt.IsZero() || s.TokenExpiresAt.IsZero() || s.AbsoluteExpiresAt.IsZero() {
		return ErrUnavailable
	}
	return nil
}

// NeedsRenewal 只在当前代临期且尚未达到绝对截止时请求推进；上一代仅复用现有代。
func (s Session) NeedsRenewal(claims Claims, now time.Time, renewBefore time.Duration) bool {
	return claims.JTI == s.JTI && claims.ExpiresAt.Sub(now) <= renewBefore && s.TokenExpiresAt.Before(s.AbsoluteExpiresAt)
}

// Renew 生成下一代会话，不修改原值；并发宽限不突破原令牌及会话截止。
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
