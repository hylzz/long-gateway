// Package admin 实现管理员登录、会话管理、账号维护、角色授权和菜单维护的执行流程。
package admin

import (
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const (
	maxConcurrentPasswordChecks = 16
)

// AuthService 处理登录、身份验证、续签、退出和改密；登录与改密共用 16 个密码计算名额，超限立即拒绝。
type AuthService struct {
	repo          domain.Repository
	sessions      domain.Sessions
	tokens        domain.Tokens
	passwords     domain.Passwords
	tokenTTL      time.Duration
	sessionTTL    time.Duration
	renewBefore   time.Duration
	passwordSlots chan struct{}
}

// NewAuthService 创建认证服务；调用方须保证有效期为正整数秒、JWT 有效期不长于会话、续签窗口小于 JWT 有效期。
func NewAuthService(repo domain.Repository, sessions domain.Sessions, tokens domain.Tokens, passwords domain.Passwords, tokenTTL, sessionTTL, renewBefore time.Duration) *AuthService {
	return &AuthService{repo: repo, sessions: sessions, tokens: tokens, passwords: passwords,
		tokenTTL: tokenTTL, sessionTTL: sessionTTL, renewBefore: renewBefore, passwordSlots: make(chan struct{}, maxConcurrentPasswordChecks)}
}
