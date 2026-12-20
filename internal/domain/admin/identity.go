// Package admin 定义管理员身份与在线会话的不变量，不依赖存储或 HTTP 框架。
package admin

import (
	"context"
	"errors"
	"regexp"
	"time"
)

var (
	// ErrInvalid 表示凭证、账号或会话无效；不区分用户名是否存在。
	ErrInvalid = errors.New("invalid admin token")
	// ErrUnavailable 表示无法可信确认在线身份，调用方必须拒绝放行。
	ErrUnavailable = errors.New("admin authentication unavailable")
	// ErrPassword 表示新旧密码不满足修改契约。
	ErrPassword = errors.New("invalid password change")
	// ErrBusy 表示登录验证已达到并发上限。
	ErrBusy = errors.New("admin login busy")
	// ErrPasswordRequired 表示首次改密完成前不能进入普通管理用例。
	ErrPasswordRequired = errors.New("password change required")
)

const (
	// ScopePlatform 是不归属于客户或部门的平台范围。
	ScopePlatform = "platform"
	// ScopeTenant 是账号所属客户内的管理范围。
	ScopeTenant = "tenant"
	// ScopeOrg 是账号所属部门及子树的管理范围。
	ScopeOrg = "org"
	// ScopeApp 是所属部门内显式绑定 App 的管理范围。
	ScopeApp = "app"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,63}$`)

const (
	minPasswordBytes = 12
	maxPasswordBytes = 72
)

// ValidUsername 校验全局登录标识，不隐式改写大小写或空白。
func ValidUsername(username string) bool { return usernamePattern.MatchString(username) }

// ValidNewPassword 限定首次设置的密码为 12–72 字节，避免 bcrypt 静默截断。
func ValidNewPassword(password string) bool {
	return len(password) >= minPasswordBytes && len(password) <= maxPasswordBytes
}

// ValidLoginPassword 允许验证历史密码，但拒绝空输入及超过 bcrypt 字节上限的输入。
func ValidLoginPassword(password string) bool {
	return len(password) > 0 && len(password) <= maxPasswordBytes
}

// Identity 是从 PostgreSQL 同一查询取得的当前账号及授权版本；不包含密码。
type Identity struct {
	ID                 string  `json:"id"`                   // 稳定账号 UUID。
	Username           string  `json:"username"`             // 全局唯一登录名。
	Nickname           string  `json:"nickname"`             // 展示名，可为空。
	RoleID             string  `json:"role_id"`              // 当前唯一角色。
	Scope              string  `json:"scope"`                // 当前角色管理范围。
	TenantID           *string `json:"tenant_id"`            // 平台为空，其余为所属客户。
	OrgID              *string `json:"org_id"`               // 平台为空，其余为唯一所属部门。
	MustChangePassword bool    `json:"must_change_password"` // 首次登录仅能执行身份、改密及退出操作。
	CredentialVersion  int64   `json:"-"`                    // 持久凭证失效版本，不向前端暴露。
	SessionEpoch       int64   `json:"-"`                    // 全局登录代际，用于恢复后拒绝旧会话。
	AuthVersion        int64   `json:"-"`                    // 当前授权快照版本，供后续 API 授权使用。
}

// Account 包含密码验证所需的私有数据，禁止作为 HTTP 响应输出。
type Account struct {
	Identity
	PasswordHash string     // bcrypt 编码；不得记录日志或发送给调用方。
	Status       string     // active 或 disabled。
	DeletedAt    *time.Time // 非空表示账号已软删除。
}

// Active 判断账号是否允许认证；资源启停不代替账号自身状态。
func (a Account) Active() bool { return a.Status == "active" && a.DeletedAt == nil }

// Session 是一次登录的可撤销状态；Redis 丢失时不允许凭 JWT 重建。
type Session struct {
	UserID             string    `json:"user_id"`                 // 所属账号。
	TenantID           *string   `json:"tenant_id"`               // 签发时的客户归属，须与在线值一致。
	OrgID              *string   `json:"org_id"`                  // 签发时的唯一部门归属。
	SID                string    `json:"sid"`                     // 随机会话标识。
	JTI                string    `json:"current_jti"`             // 当前 token 代际。
	CredentialVersion  int64     `json:"credential_version"`      // 签发时的凭证版本。
	SessionEpoch       int64     `json:"session_epoch"`           // 签发时的全局登录代际。
	IssuedAt           time.Time `json:"issued_at"`               // 登录起点 UTC。
	AbsoluteExpiresAt  time.Time `json:"absolute_expires_at"`     // 会话绝对截止，不因续签推迟。
	TokenIssuedAt      time.Time `json:"current_token_issued_at"` // 当前 JWT 签发时间，与登录起点分离。
	PreviousJTI        string    `json:"previous_jti"`            // 上一代标识，仅用于短暂并发宽限。
	PreviousIssuedAt   time.Time `json:"previous_issued_at"`      // 上一代签发时间，防止 claims 混用。
	PreviousExpiresAt  time.Time `json:"previous_expires_at"`     // 上一代原始截止时间。
	PreviousValidUntil time.Time `json:"previous_valid_until"`    // 宽限截止，不突破旧 JWT 或会话截止。
	TokenExpiresAt     time.Time `json:"token_expires_at"`        // 当前 JWT 截止。
}

// Claims 只携带凭证和会话标识，不能作为当前角色或数据范围依据。
type Claims struct {
	UserID            string    // JWT subject，稳定账号 UUID。
	SID               string    // Redis 在线会话标识。
	JTI               string    // JWT 唯一代际标识。
	CredentialVersion int64     // 签发时的凭证版本。
	SessionEpoch      int64     // 签发时的登录代际。
	IssuedAt          time.Time // 签发时间。
	ExpiresAt         time.Time // token 截止时间。
}

// Matches 同时校验 JWT、会话、当前账号的归属和失效版本。
func (s Session) Matches(c Claims, a Account, now time.Time) bool {
	current := s.JTI == c.JTI && s.TokenIssuedAt.Equal(c.IssuedAt) && s.TokenExpiresAt.Equal(c.ExpiresAt)
	previous := s.PreviousJTI != "" && s.PreviousJTI == c.JTI && now.Before(s.PreviousValidUntil) &&
		s.PreviousIssuedAt.Equal(c.IssuedAt) && s.PreviousExpiresAt.Equal(c.ExpiresAt) &&
		!s.PreviousValidUntil.After(s.PreviousExpiresAt) && !s.PreviousValidUntil.After(s.AbsoluteExpiresAt)
	return (current || previous) && c.ExpiresAt.After(now) && !c.IssuedAt.After(now) && a.Active() && s.UserID == a.ID && c.UserID == a.ID &&
		s.SID == c.SID &&
		s.CredentialVersion == a.CredentialVersion && c.CredentialVersion == a.CredentialVersion &&
		s.SessionEpoch == a.SessionEpoch && c.SessionEpoch == a.SessionEpoch &&
		sameID(s.TenantID, a.TenantID) && sameID(s.OrgID, a.OrgID) &&
		!s.TokenIssuedAt.Before(s.IssuedAt) && !s.TokenIssuedAt.After(now) && s.TokenExpiresAt.After(s.TokenIssuedAt) &&
		!s.IssuedAt.After(now) && s.TokenExpiresAt.After(now) &&
		s.AbsoluteExpiresAt.After(now) && !s.TokenExpiresAt.After(s.AbsoluteExpiresAt)
}

func sameID(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// Repository 提供单条一致查询的在线账号快照，不缓存认证结果。
type Repository interface {
	ByUsername(context.Context, string) (Account, error)
	ByID(context.Context, string) (Account, error)
	ExistsUsername(context.Context, string) (bool, error)
	// WithinIdentityTransaction 在授权锁与代际行锁内执行身份写用例，失败全部回滚。
	WithinIdentityTransaction(context.Context, func(IdentityStore) error) error
}

// Sessions 提供有期限的在线状态；不存在与依赖故障必须可区分。
type Sessions interface {
	Create(context.Context, Session) error
	Get(context.Context, string, string) (Session, error)
	// Rotate 仅替换仍匹配的会话；竞争失败返回胜者，缺失时绝不重建。
	Rotate(context.Context, Session, Session) (Session, error)
	// Delete 幂等撤销指定 sid，不要求会话仍存在。
	Delete(context.Context, string, string) error
}

// Tokens 封装成熟 JWT 实现，强制算法、签名、issuer 和时间校验。
type Tokens interface {
	Sign(Claims) (string, error)
	Parse(string) (Claims, error)
}

// Passwords 校验密码；账号不存在时也执行等价成本的验证。
type Passwords interface {
	Verify(hash, password string) bool
	Hash(password string) (string, error)
}
