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
		IssuedAt: now, TokenIssuedAt: now, TokenExpiresAt: c.ExpiresAt, AbsoluteExpiresAt: now.Add(time.Hour)}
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

func TestPreviousTokenGraceIsBounded(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	account := Account{Identity: Identity{ID: "user", CredentialVersion: 1, SessionEpoch: 1}, Status: "active"}
	old := Claims{UserID: "user", SID: "sid", JTI: "old", CredentialVersion: 1, SessionEpoch: 1,
		IssuedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
	session := Session{UserID: "user", SID: "sid", JTI: "current", CredentialVersion: 1, SessionEpoch: 1,
		IssuedAt: old.IssuedAt, TokenIssuedAt: now, TokenExpiresAt: now.Add(2 * time.Minute), AbsoluteExpiresAt: now.Add(time.Hour),
		PreviousJTI: old.JTI, PreviousIssuedAt: old.IssuedAt, PreviousExpiresAt: old.ExpiresAt, PreviousValidUntil: now.Add(30 * time.Second)}
	if !session.Matches(old, account, now) {
		t.Fatal("previous token rejected during grace")
	}
	for _, tc := range []struct {
		name   string
		change func(*Session, *Claims)
		at     time.Time
	}{
		{"grace ended", func(*Session, *Claims) {}, now.Add(30 * time.Second)},
		{"wrong issued time", func(_ *Session, c *Claims) { c.IssuedAt = c.IssuedAt.Add(time.Second) }, now},
		{"grace beyond original expiry", func(s *Session, _ *Claims) { s.PreviousValidUntil = old.ExpiresAt.Add(time.Second) }, now},
		{"old token expired", func(s *Session, c *Claims) { c.ExpiresAt = now; s.PreviousExpiresAt = now; s.PreviousValidUntil = now }, now},
		{"stale credential", func(_ *Session, c *Claims) { c.CredentialVersion++ }, now},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := session, old
			tc.change(&s, &c)
			if s.Matches(c, account, tc.at) {
				t.Fatal("invalid previous token accepted")
			}
		})
	}
}
