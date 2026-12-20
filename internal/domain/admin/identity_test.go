package admin

import (
	"testing"
	"time"
)

func TestSessionMatchesCurrentIdentity(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tenant, org := "tenant", "org"
	a := Account{Identity: Identity{ID: "user", TenantID: &tenant, OrgID: &org, CredentialVersion: 1, SessionEpoch: 1}, Status: "active"}
	c := Claims{UserID: "user", SID: "sid", JTI: "jti", CredentialVersion: 1, SessionEpoch: 1, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
	s := Session{UserID: "user", TenantID: &tenant, OrgID: &org, SID: "sid", JTI: "jti", CredentialVersion: 1, SessionEpoch: 1,
		IssuedAt: now, TokenExpiresAt: c.ExpiresAt, AbsoluteExpiresAt: now.Add(time.Hour)}
	if !s.Matches(c, a, now) {
		t.Fatal("valid session rejected")
	}
	for _, tc := range []struct {
		name   string
		change func(*Session, *Account)
	}{
		{"disabled", func(_ *Session, a *Account) { a.Status = "disabled" }},
		{"deleted", func(_ *Session, a *Account) { a.DeletedAt = &now }},
		{"credential", func(_ *Session, a *Account) { a.CredentialVersion++ }},
		{"epoch", func(_ *Session, a *Account) { a.SessionEpoch++ }},
		{"tenant", func(_ *Session, a *Account) { a.TenantID = nil }},
		{"department", func(_ *Session, a *Account) { other := "other"; a.OrgID = &other }},
		{"jti", func(s *Session, _ *Account) { s.JTI = "old" }},
		{"expiry", func(s *Session, _ *Account) { s.AbsoluteExpiresAt = now }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, account := s, a
			tc.change(&session, &account)
			if session.Matches(c, account, now) {
				t.Fatal("invalid session accepted")
			}
		})
	}
}
