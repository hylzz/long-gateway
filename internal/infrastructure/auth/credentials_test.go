package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/hylzz/long-gateway/config"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

func TestTokenValidation(t *testing.T) {
	cfg := config.JWT{SigningKey: strings.Repeat("k", 32), Issuer: "test", ExpiresTime: "30m", SessionTime: "12h"}
	tokens, _, _, err := NewTokens(cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	c := domain.Claims{UserID: uuid.NewString(), SID: uuid.NewString(), JTI: uuid.NewString(),
		CredentialVersion: 1, SessionEpoch: 1, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
	raw, err := tokens.Sign(c)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Parse(raw); err != nil || got != c {
		t.Fatalf("valid claims: %+v %v", got, err)
	}
	for _, tc := range []struct {
		name   string
		alter  func(*claims)
		method jwt.SigningMethod
		key    string
	}{
		{"wrong signature", func(*claims) {}, jwt.SigningMethodHS256, strings.Repeat("x", 32)},
		{"wrong algorithm", func(*claims) {}, jwt.SigningMethodHS384, cfg.SigningKey},
		{"expired", func(c *claims) { c.ExpiresAt = jwt.NewNumericDate(now.Add(-time.Second)) }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"missing expiry", func(c *claims) { c.ExpiresAt = nil }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"missing issued", func(c *claims) { c.IssuedAt = nil }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"future issued", func(c *claims) { c.IssuedAt = jwt.NewNumericDate(now.Add(time.Hour)) }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"wrong issuer", func(c *claims) { c.Issuer = "other" }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"wrong audience", func(c *claims) { c.Audience = jwt.ClaimStrings{"other"} }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"bad subject", func(c *claims) { c.Subject = "bad}" }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"missing sid", func(c *claims) { c.SID = "" }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"missing jti", func(c *claims) { c.ID = "" }, jwt.SigningMethodHS256, cfg.SigningKey},
		{"invalid epoch", func(c *claims) { c.SessionEpoch = 0 }, jwt.SigningMethodHS256, cfg.SigningKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var altered claims
			_, _, err := jwt.NewParser().ParseUnverified(raw, &altered)
			if err != nil {
				t.Fatal(err)
			}
			tc.alter(&altered)
			invalid, err := jwt.NewWithClaims(tc.method, altered).SignedString([]byte(tc.key))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tokens.Parse(invalid); err != domain.ErrInvalid {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestPasswordContract(t *testing.T) {
	passwords, err := NewPasswords()
	if err != nil {
		t.Fatal(err)
	}
	// 密码前后空格是原文的一部分，不进行隐式 trim。
	password := " a long password "
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if !passwords.Verify(hash, password) || passwords.Verify(hash, strings.TrimSpace(password)) ||
		passwords.Verify("", password) {
		t.Fatal("password contract violated")
	}
	for _, password := range []string{"short", strings.Repeat("a", 73), strings.Repeat("中", 25)} {
		if _, err := HashPassword(password); err == nil {
			t.Fatal("invalid password accepted")
		}
	}
}

func TestConfigRejectsInsecureDefaults(t *testing.T) {
	for _, cfg := range []config.JWT{
		{SigningKey: "please-change-me", Issuer: "test", ExpiresTime: "30m", SessionTime: "12h"},
		{SigningKey: strings.Repeat("k", 32), Issuer: "test", ExpiresTime: "0s", SessionTime: "12h"},
		{SigningKey: strings.Repeat("k", 32), Issuer: "test", ExpiresTime: "30m", SessionTime: "5m"},
		{SigningKey: strings.Repeat("k", 32), ExpiresTime: "30m", SessionTime: "12h"},
	} {
		if _, _, _, err := NewTokens(cfg); err == nil {
			t.Fatal("invalid config accepted")
		}
	}
}
