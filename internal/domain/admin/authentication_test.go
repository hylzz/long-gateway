package admin

import (
	"errors"
	"testing"
	"time"
)

func TestAuthenticationRules(t *testing.T) {
	account := Account{Identity: Identity{ID: "user", RoleID: "role", Scope: ScopePlatform,
		CredentialVersion: 1, SessionEpoch: 1, AuthVersion: 1}, Status: "active", PasswordHash: "old"}
	if err := account.CheckLogin(true); err != nil {
		t.Fatal(err)
	}
	if err := account.CheckLogin(false); !errors.Is(err, ErrInvalid) {
		t.Fatal("wrong password accepted", err)
	}
	for _, change := range []func(*Account){
		func(a *Account) { a.Status = "disabled" },
		func(a *Account) { a.CredentialVersion++ },
		func(a *Account) { a.SessionEpoch++ },
		func(a *Account) { a.PasswordHash = "new" },
	} {
		current := account
		change(&current)
		if err := current.ConfirmLogin(account); !errors.Is(err, ErrInvalid) {
			t.Fatal("changed credential accepted", err)
		}
	}
	if err := account.CheckPasswordChange(account.Identity, "old"); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Account){
		func(a *Account) { a.RoleID = "other" },
		func(a *Account) { a.AuthVersion++ },
		func(a *Account) { a.CredentialVersion++ },
		func(a *Account) { a.SessionEpoch++ },
		func(a *Account) { a.PasswordHash = "new" },
		func(a *Account) { a.Status = "disabled" },
	} {
		current := account
		change(&current)
		if err := current.CheckPasswordChange(account.Identity, "old"); !errors.Is(err, ErrInvalid) {
			t.Fatal("stale password change accepted", err)
		}
	}
	identity := account.Identity
	identity.MustChangePassword = true
	for _, action := range []AuthAction{AccessProfile, AccessPassword} {
		if err := identity.CheckAccess(action); err != nil {
			t.Fatal("recovery action denied", err)
		}
	}
	if err := identity.CheckAccess(AccessManagement); !errors.Is(err, ErrPasswordRequired) {
		t.Fatal("forced change bypassed", err)
	}
	if err := identity.CheckAccess(AuthAction(255)); !errors.Is(err, ErrInvalid) {
		t.Fatal("unknown action accepted", err)
	}
	if err := ValidatePasswordChange("old password value", "new password value"); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePasswordChange("same password value", "same password value"); !errors.Is(err, ErrPassword) {
		t.Fatal("unchanged password accepted", err)
	}
}

func TestSessionRenewalRules(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	account := Account{Identity: Identity{ID: "user", CredentialVersion: 1, SessionEpoch: 1}, Status: "active"}
	session := NewSession(account, "sid", "first", now, time.Minute, 90*time.Second)
	if err := session.CheckStoredIdentity("user", "sid"); err != nil {
		t.Fatal(err)
	}
	if err := session.CheckStoredIdentity("other", "sid"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("foreign stored session accepted", err)
	}
	if session.NeedsRenewal(session.Claims(), now, 10*time.Second) {
		t.Fatal("renewed before window")
	}
	at := now.Add(55 * time.Second)
	if !session.NeedsRenewal(session.Claims(), at, 10*time.Second) {
		t.Fatal("renewal window ignored")
	}
	next := session.Renew("second", at, time.Minute)
	if next.TokenExpiresAt != session.AbsoluteExpiresAt || next.PreviousValidUntil != session.TokenExpiresAt {
		t.Fatal("renewal exceeded absolute or previous expiry", next)
	}
	if next.AbsoluteExpiresAt != session.AbsoluteExpiresAt || session.JTI != "first" {
		t.Fatal("renewal mutated source or extended session")
	}
	if next.NeedsRenewal(session.Claims(), at, 10*time.Second) || next.NeedsRenewal(next.Claims(), at, time.Minute) {
		t.Fatal("old generation or absolute deadline renewed")
	}
	if !next.Matches(session.Claims(), account, at) || next.Matches(session.Claims(), account, session.TokenExpiresAt) {
		t.Fatal("previous token grace boundary violated")
	}
	if next.Claims().JTI != "second" {
		t.Fatal("claims do not reflect current generation")
	}
}

func TestBootstrapRules(t *testing.T) {
	role := BootstrapRole("role")
	if err := CheckBootstrapRole(role); err != nil {
		t.Fatal(err)
	}
	account := BootstrapAccount("id", "admin", "hash", role)
	if !account.MustChangePassword || !account.Active() || account.RoleID != role.ID || account.Scope != ScopePlatform ||
		account.TenantID != nil || account.OrgID != nil || account.PasswordHash != "hash" {
		t.Fatal("invalid seed identity", account.Identity)
	}
	for _, change := range []func(*Role){
		func(r *Role) { r.Scope = ScopeTenant },
		func(r *Role) { r.Code = "other" },
		func(r *Role) { r.Builtin = false },
		func(r *Role) { r.Delegatable = true },
	} {
		current := role
		change(&current)
		if err := CheckBootstrapRole(current); !errors.Is(err, ErrConflict) {
			t.Fatal("invalid bootstrap role accepted", err)
		}
	}
}

func TestOrgSubtreeCompleteness(t *testing.T) {
	nodes := []OrgTraversal{{ID: "root"}, {ID: "child", Depth: MaxOrgDepth - 1}}
	if ids, err := OrgSubtreeIDs(nodes); err != nil || len(ids) != 2 {
		t.Fatal(ids, err)
	}
	for _, invalid := range [][]OrgTraversal{
		{{ID: "cycle", Cycle: true}}, {{ID: "truncated", Depth: MaxOrgDepth}}, make([]OrgTraversal, MaxOrgSubtree+1),
	} {
		if _, err := OrgSubtreeIDs(invalid); !errors.Is(err, ErrUnavailable) {
			t.Fatal("incomplete scope accepted", err)
		}
	}
	if _, err := OrgSubtreeIDs(nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("missing root accepted", err)
	}
}
