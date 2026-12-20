// Package admin 编排管理员认证、账号、角色授权与菜单用例。
package admin

import (
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const (
	maxConcurrentPasswordChecks = 16
)

// AuthService 编排在线认证；登录与改密共享 16 个密码计算名额，超限快速拒绝。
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

// NewAuthService 创建认证用例；装配层须保证 TTL 为正整数秒、token 不长于会话、续签窗口小于 token TTL。
func NewAuthService(repo domain.Repository, sessions domain.Sessions, tokens domain.Tokens, passwords domain.Passwords, tokenTTL, sessionTTL, renewBefore time.Duration) *AuthService {
	return &AuthService{repo: repo, sessions: sessions, tokens: tokens, passwords: passwords,
		tokenTTL: tokenTTL, sessionTTL: sessionTTL, renewBefore: renewBefore, passwordSlots: make(chan struct{}, maxConcurrentPasswordChecks)}
}
