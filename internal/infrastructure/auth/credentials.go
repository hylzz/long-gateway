// Package auth 实现密码哈希和严格的 JWT 凭证验证。
package auth

import (
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/hylzz/long-gateway/config"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// Passwords 使用 bcrypt 默认成本，并为不存在的账号保留等价验证路径。
type Passwords struct {
	dummy []byte
}

// NewPasswords 预生成虚拟哈希，不保存或输出明文密码。
func NewPasswords() (*Passwords, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(uuid.NewString()), bcrypt.DefaultCost)
	return &Passwords{dummy: hash}, err
}

// HashPassword 校验新设密码的字节范围后生成 bcrypt 哈希。
func HashPassword(password string) (string, error) {
	if !domain.ValidNewPassword(password) {
		return "", fmt.Errorf("password must contain 12 to 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

// Hash 验证新密码长度并生成 bcrypt 哈希，不保留明文。
func (p *Passwords) Hash(password string) (string, error) { return HashPassword(password) }

// Verify 不修改密码原文；空哈希使用虚拟账号成本并始终返回失败。
func (p *Passwords) Verify(hash, password string) bool {
	if hash == "" {
		_ = bcrypt.CompareHashAndPassword(p.dummy, []byte(password))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

type claims struct {
	jwt.RegisteredClaims
	SID               string `json:"sid"`
	CredentialVersion int64  `json:"cv"`
	SessionEpoch      int64  `json:"epoch"`
}

// Tokens 固定采用 HS256；签名密钥及 issuer 仅在启动时加载。
type Tokens struct {
	key    []byte
	issuer string
}

// NewTokens 验证显式密钥及 TTL；不接受仓库旧的示例密钥。
func NewTokens(cfg config.JWT) (*Tokens, time.Duration, time.Duration, error) {
	tokenTTL, err := time.ParseDuration(cfg.ExpiresTime)
	if err != nil || tokenTTL < time.Second || tokenTTL%time.Second != 0 {
		return nil, 0, 0, fmt.Errorf("jwt.expires-time must be a positive whole-second duration")
	}
	sessionTTL, err := time.ParseDuration(cfg.SessionTime)
	if err != nil || sessionTTL < tokenTTL || sessionTTL%time.Second != 0 {
		return nil, 0, 0, fmt.Errorf("jwt.session-time must be a whole-second duration not shorter than expires-time")
	}
	if len(cfg.SigningKey) < 32 || strings.TrimSpace(cfg.Issuer) == "" {
		return nil, 0, 0, fmt.Errorf("JWT requires an explicit signing key of at least 32 bytes and a nonempty issuer")
	}
	return &Tokens{key: []byte(cfg.SigningKey), issuer: cfg.Issuer}, tokenTTL, sessionTTL, nil
}

// Sign 生成不包含角色或客户范围的身份凭证。
func (t *Tokens) Sign(c domain.Claims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: t.issuer, Subject: c.UserID, ID: c.JTI,
			Audience: jwt.ClaimStrings{"long-gateway-admin"},
			IssuedAt: jwt.NewNumericDate(c.IssuedAt), ExpiresAt: jwt.NewNumericDate(c.ExpiresAt),
		},
		SID: c.SID, CredentialVersion: c.CredentialVersion, SessionEpoch: c.SessionEpoch,
	}).SignedString(t.key)
}

// Parse 强制签名算法、签名、issuer、audience 和有效期，非法输入统一为无效凭证。
func (t *Tokens) Parse(raw string) (domain.Claims, error) {
	if len(raw) == 0 || len(raw) > 8192 {
		return domain.Claims{}, domain.ErrInvalid
	}
	var c claims
	parsed, err := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return t.key, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(t.issuer),
		jwt.WithAudience("long-gateway-admin"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !parsed.Valid || c.IssuedAt == nil || c.ExpiresAt == nil ||
		!validUUID(c.Subject) || !validUUID(c.SID) || !validUUID(c.ID) ||
		c.CredentialVersion < 1 || c.SessionEpoch < 1 || !c.ExpiresAt.After(c.IssuedAt.Time) {
		return domain.Claims{}, domain.ErrInvalid
	}
	return domain.Claims{UserID: c.Subject, SID: c.SID, JTI: c.ID, CredentialVersion: c.CredentialVersion,
		SessionEpoch: c.SessionEpoch, IssuedAt: c.IssuedAt.Time.UTC(), ExpiresAt: c.ExpiresAt.Time.UTC()}, nil
}

func validUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}
