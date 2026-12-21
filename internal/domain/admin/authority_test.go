package admin

import (
	"errors"
	"reflect"
	"testing"
)

// authorityPolicy 是无框架的测试策略，只提供已计算的授权事实。
type authorityPolicy struct {
	roles  map[string]Role
	grants map[string][]string
	allow  bool
}

func (p authorityPolicy) Allows(string, string, string) (bool, error) { return p.allow, nil }
func (p authorityPolicy) Role(id string) (Role, bool)                 { r, ok := p.roles[id]; return r, ok }
func (p authorityPolicy) PermissionIDs(id string) []string {
	return append([]string{}, p.grants[id]...)
}

func newTestAuthority(scope string) *Authority {
	tenant, org := "tenant-a", "org-a"
	roles := []Role{
		{ID: "actor", Scope: scope, Version: 1},
		{ID: "platform", Scope: ScopePlatform, Version: 1},
		{ID: "tenant", Scope: ScopeTenant, Delegatable: true, Version: 1},
		{ID: "org", Scope: ScopeOrg, Delegatable: true, Version: 1},
		{ID: "app", Scope: ScopeApp, Delegatable: true, Version: 1},
		{ID: "private", Scope: ScopeOrg, Version: 1},
		{ID: "stronger", Scope: ScopeOrg, Delegatable: true, Version: 1},
	}
	policy := authorityPolicy{roles: map[string]Role{}, grants: map[string][]string{}, allow: true}
	for _, r := range roles {
		policy.roles[r.ID] = r
		policy.grants[r.ID] = []string{"read"}
	}
	policy.grants["stronger"] = []string{"read", "write"}
	actor := Account{Identity: Identity{ID: "user", RoleID: "actor", Scope: scope, TenantID: &tenant, OrgID: &org}, Status: "active"}
	if scope == ScopePlatform {
		actor.TenantID, actor.OrgID = nil, nil
	}
	return &Authority{actor: actor, policy: policy, orgIDs: []string{org, "org-child"}, data: PolicyData{Roles: roles, Permissions: []Permission{{ID: "read"}, {ID: "write"}}}}
}

func TestAuthorityOperationScopes(t *testing.T) {
	tests := []struct {
		name       string
		operations []Operation
		scopes     []string
	}{
		{
			name:       "global administration",
			operations: []Operation{CreateRole, UpdateRole, DeleteRole, SetPermissions, ListMenus, GetMenu, CreateMenu, UpdateMenu, DeleteMenu, SetRoleMenus},
			scopes:     []string{ScopePlatform},
		},
		{
			name:       "account administration and authorization queries",
			operations: []Operation{ListUsers, GetUser, CreateUser, UpdateUser, DeleteUser, ListRoles, GetRole, GetPermissions, GetRoleMenus, ListAPIs},
			scopes:     []string{ScopePlatform, ScopeTenant, ScopeOrg},
		},
		{
			name:       "own navigation",
			operations: []Operation{CurrentMenus},
			scopes:     []string{ScopePlatform, ScopeTenant, ScopeOrg, ScopeApp},
		},
		{
			name:       "undefined operation",
			operations: []Operation{"", "apps.future"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, scope := range []string{ScopePlatform, ScopeTenant, ScopeOrg, ScopeApp, "", "unknown"} {
				t.Run("scope="+scope, func(t *testing.T) {
					authority := newTestAuthority(scope)
					wantAllowed := false
					for _, allowedScope := range test.scopes {
						if scope == allowedScope {
							wantAllowed = true
						}
					}
					for _, op := range test.operations {
						err := authority.Allows(op)
						if wantAllowed && err != nil || !wantAllowed && !errors.Is(err, ErrForbidden) {
							t.Errorf("operation=%s: error=%v, wantAllowed=%t", op, err, wantAllowed)
						}
					}
				})
			}
		})
	}
}

func TestAuthorityScopeDoesNotReplaceAPIPermission(t *testing.T) {
	for _, scope := range []string{ScopePlatform, ScopeTenant, ScopeOrg, ScopeApp} {
		t.Run(scope, func(t *testing.T) {
			authority := newTestAuthority(scope)
			policy := authority.policy.(authorityPolicy)
			policy.allow = false
			authority.policy = policy
			// 即使身份范围允许，本人导航等操作也不能绕过 API 权限。
			for _, op := range []Operation{CurrentMenus, ListUsers, CreateMenu} {
				if err := authority.Allows(op); !errors.Is(err, ErrForbidden) {
					t.Errorf("operation=%s: expected API permission rejection, got %v", op, err)
				}
			}
		})
	}
}

func TestAuthorityDelegationAndScope(t *testing.T) {
	cases := []struct {
		scope   string
		allowed []string
	}{
		{ScopePlatform, []string{"platform", "tenant", "org", "app", "private"}},
		{ScopeTenant, []string{"tenant", "org", "app"}},
		{ScopeOrg, []string{"org", "app"}},
		{ScopeApp, nil},
	}
	for _, tc := range cases {
		t.Run(tc.scope, func(t *testing.T) {
			authority := newTestAuthority(tc.scope)
			allowed := map[string]bool{}
			for _, id := range tc.allowed {
				allowed[id] = true
			}
			for _, role := range authority.data.Roles {
				if role.ID == "actor" {
					continue
				}
				if got := authority.CanDelegate(role); got != allowed[role.ID] {
					t.Errorf("delegate %s=%v", role.ID, got)
				}
			}
			if err := authority.Allows(CreateMenu); (err == nil) != (tc.scope == ScopePlatform) {
				t.Errorf("menu write scope: %v", err)
			}
			if err := authority.Allows(CurrentMenus); err != nil {
				t.Fatal(err)
			}
			if tc.scope == ScopeApp {
				if _, err := authority.CurrentRole(); err != nil {
					t.Fatal("app must read own role", err)
				}
				if _, err := authority.VisibleRole("actor"); !errors.Is(err, ErrNotFound) {
					t.Fatal("app cannot delegate roles")
				}
			}
		})
	}
}

func TestAuthorityUserBoundaryAndTransitions(t *testing.T) {
	authority := newTestAuthority(ScopeOrg)
	tenant, own, child, sibling, foreign := "tenant-a", "org-a", "org-child", "sibling", "tenant-b"
	for _, org := range []*string{&own, &child} {
		if err := authority.CheckOrg(&tenant, org, tenant); err != nil {
			t.Fatal(err)
		}
	}
	if err := authority.CheckOrg(&tenant, &sibling, tenant); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err := authority.CheckOrg(nil, &own, foreign); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err := authority.CheckUserFilter(&foreign); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	scope := authority.UserScope()
	scope.OrgIDs[0] = "changed"
	if authority.UserScope().OrgIDs[0] != "org-a" {
		t.Fatal("scope leaked internal slice")
	}
	before := ManagedUser{Identity: Identity{RoleID: "org", Scope: ScopeOrg, TenantID: &tenant, OrgID: &own}, Status: "active", Version: 4}
	if err := authority.MutableUser(before, 3); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	nickname := "new name"
	after, invalidate, err := authority.ChangeUser(before, UserChanges{Nickname: &nickname})
	if err != nil || invalidate || after.Nickname != nickname || before.Nickname != "" {
		t.Fatal("nickname transition", err)
	}
	disabled := "disabled"
	_, invalidate, err = authority.ChangeUser(before, UserChanges{Status: &disabled})
	if err != nil || !invalidate {
		t.Fatal("disable must invalidate", err)
	}
	platform := "platform"
	authority = newTestAuthority(ScopePlatform)
	if _, _, err = authority.ChangeUser(before, UserChanges{RoleID: &platform}); !errors.Is(err, ErrInput) {
		t.Fatal("cross ownership role accepted", err)
	}
}

func TestAuthorityBuiltinVersionAndLastAdministrator(t *testing.T) {
	authority := newTestAuthority(ScopePlatform)
	if _, err := authority.MutableRole(Command{ID: "org", Version: 2}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	builtin := Role{ID: "platform", Scope: ScopePlatform, Builtin: true, Version: 1}
	parent := "actor"
	if _, err := authority.ChangeRole(builtin, RoleChanges{ParentSet: true, ParentID: &parent}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := CheckDeleteRole(builtin); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := authority.CheckPermissions(builtin, []string{"read"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := authority.CheckPermissions(Role{ID: "org"}, []string{"unknown"}); !errors.Is(err, ErrInput) {
		t.Fatal(err)
	}
	if err := authority.CheckPermissions(Role{ID: "org"}, []string{"write"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if err := authority.CheckPlatformAdministrator([]string{"actor"}); !errors.Is(err, ErrConflict) {
		t.Fatal("limited platform treated as full", err)
	}
	if err := authority.CheckPlatformAdministrator([]string{"stronger"}); err != nil {
		t.Fatal(err)
	}
}

func TestManagementIdentityRejectsStaleCredentials(t *testing.T) {
	authority := newTestAuthority(ScopeOrg)
	current := authority.actor
	current.AuthVersion = 5
	expected := current.Identity
	expected.AuthVersion = 1
	if err := CheckAuthorizationIdentity(current, expected); err != nil {
		t.Fatal("auth version refresh rejected", err)
	}
	expected.CredentialVersion++
	if err := CheckAuthorizationIdentity(current, expected); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestMenuGrantInheritanceWithoutStorage(t *testing.T) {
	authority := newTestAuthority(ScopePlatform)
	parent := "platform"
	child := Role{ID: "child", Scope: ScopePlatform, ParentID: &parent, Version: 3}
	grants := []MenuGrant{{RoleID: parent, MenuID: "one"}, {RoleID: child.ID, MenuID: "two"}, {RoleID: child.ID, MenuID: "one"}}
	view, err := authority.RoleMenus(child, grants)
	if err != nil || !reflect.DeepEqual(view.EffectiveIDs, []string{"one", "two"}) || !reflect.DeepEqual(view.DirectIDs, []string{"one", "two"}) {
		t.Fatal(view, err)
	}
	before := Menu{ID: "child", ParentID: &parent, Title: "original", Version: 1}
	menus := []Menu{{ID: parent}, before}
	root := parent
	if _, err := ChangeMenu(menus[0], MenuChanges{ParentSet: true, ParentID: &before.ID}, menus); !errors.Is(err, ErrInput) {
		t.Fatal("cycle accepted", err)
	}
	if menus[0].ParentID != nil || menus[1].Title != "original" {
		t.Fatal("candidate modified source")
	}
	if err := CheckDeleteMenu(root, menus); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := CheckMenuGrants(menus, grants, view, []string{"unknown"}); !errors.Is(err, ErrInput) {
		t.Fatal(err)
	}
}
