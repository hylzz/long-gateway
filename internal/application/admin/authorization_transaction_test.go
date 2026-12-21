package admin

import (
	"context"
	"errors"
	"reflect"
	"testing"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const testRoleID = "00000000-0000-4000-8000-000000000002"

// memoryAuthorization 在内存中记录事务步骤并模拟回滚；未实现的方法被调用时立即失败，避免测试误用。
type memoryAuthorization struct {
	domain.AuthorizationStore
	events      []string
	account     domain.Account
	menus       []domain.Menu
	version     int
	audit       *domain.AuditEvent
	failAt      string
	commitError bool
	created     domain.NewUser
	user        domain.ManagedUser
}

func (s *memoryAuthorization) WithinTransaction(ctx context.Context, write bool, run func(domain.AuthorizationStore) error) error {
	if write {
		s.events = append(s.events, "begin-write")
	} else {
		s.events = append(s.events, "begin-read")
	}
	created, user := s.created, s.user
	menus, version, audit := append([]domain.Menu{}, s.menus...), s.version, s.audit
	err := run(s)
	if err == nil && s.commitError {
		err = domain.ErrUnavailable
	}
	if err != nil {
		s.menus, s.version, s.audit = menus, version, audit
		s.created, s.user = created, user
		s.events = append(s.events, "rollback")
		return err
	}
	s.events = append(s.events, "commit")
	return nil
}
func (s *memoryAuthorization) step(name string) error {
	s.events = append(s.events, name)
	if s.failAt == name {
		return domain.ErrUnavailable
	}
	return nil
}
func (s *memoryAuthorization) Account(context.Context, string) (domain.Account, error) {
	err := s.step("account")
	return s.account, err
}
func (s *memoryAuthorization) PolicyData(context.Context) (domain.PolicyData, error) {
	err := s.step("policy")
	return domain.PolicyData{Roles: []domain.Role{{ID: testRoleID, Scope: domain.ScopePlatform}}, Permissions: []domain.Permission{{ID: "read"}}}, err
}
func (s *memoryAuthorization) Menus(context.Context) ([]domain.Menu, error) {
	err := s.step("menus")
	return append([]domain.Menu{}, s.menus...), err
}
func (s *memoryAuthorization) InsertMenu(_ context.Context, m domain.Menu) (domain.Menu, error) {
	if err := s.step("insert"); err != nil {
		return domain.Menu{}, err
	}
	m.Version = 1
	s.menus = append(s.menus, m)
	return m, nil
}
func (s *memoryAuthorization) ActivePlatformRoles(context.Context) ([]string, error) {
	err := s.step("active-roles")
	return []string{testRoleID}, err
}
func (s *memoryAuthorization) AdvanceAuthorization(context.Context) error {
	if err := s.step("advance"); err != nil {
		return err
	}
	s.version++
	return nil
}
func (s *memoryAuthorization) AppendAudit(_ context.Context, event domain.AuditEvent) error {
	if err := s.step("audit"); err != nil {
		return err
	}
	s.audit = &event
	return nil
}

type authorizationPolicy struct {
	role  domain.Role
	allow bool
}

func (p authorizationPolicy) Allows(string, string, string) (bool, error) { return p.allow, nil }
func (p authorizationPolicy) Role(id string) (domain.Role, bool)          { return p.role, id == p.role.ID }
func (p authorizationPolicy) PermissionIDs(string) []string               { return []string{"read"} }
func newMenuServiceFixture() (*memoryAuthorization, *MenuService) {
	store := &memoryAuthorization{account: domain.Account{Identity: domain.Identity{ID: "00000000-0000-4000-8000-000000000001", RoleID: testRoleID, Scope: domain.ScopePlatform}, Status: "active"}, menus: []domain.Menu{}}
	executor := NewAuthorizationExecutor(store, func(data domain.PolicyData) (domain.Policy, error) {
		return authorizationPolicy{role: data.Roles[0], allow: true}, nil
	})
	return store, NewMenuService(executor)
}

func TestAuthorizationApplicationTransactionOrder(t *testing.T) {
	store, menus := newMenuServiceFixture()
	menu, err := menus.CreateMenu(context.Background(), store.account.Identity, domain.NewMenu{Code: "report", Title: "报表"}, "request-one")
	if err != nil || menu.ID == "" {
		t.Fatal(menu, err)
	}
	want := []string{"begin-write", "account", "policy", "menus", "insert", "policy", "active-roles", "advance", "audit", "commit"}
	if !reflect.DeepEqual(store.events, want) {
		t.Fatal(store.events)
	}
	if store.audit == nil || store.audit.Action != string(domain.CreateMenu) || store.audit.ResourceID != menu.ID || store.audit.RequestID != "request-one" || store.version != 1 {
		t.Fatal("audit or revision missing")
	}
	store.events = nil
	tree, err := menus.ListMenus(context.Background(), store.account.Identity)
	if err != nil || len(tree.Items) != 1 {
		t.Fatal(tree, err)
	}
	if !reflect.DeepEqual(store.events, []string{"begin-read", "account", "policy", "menus", "commit"}) {
		t.Fatal("read performed write workflow", store.events)
	}
}

func TestAuthorizationApplicationRollbackAndDeniedIdentity(t *testing.T) {
	for _, stage := range []string{"insert", "active-roles", "advance", "audit", "commit"} {
		t.Run(stage, func(t *testing.T) {
			store, menus := newMenuServiceFixture()
			store.failAt = stage
			store.commitError = stage == "commit"
			result, err := menus.CreateMenu(context.Background(), store.account.Identity, domain.NewMenu{Code: "report", Title: "报表"}, "request")
			if !errors.Is(err, domain.ErrUnavailable) || result.ID != "" || len(store.menus) != 0 || store.version != 0 || store.audit != nil {
				t.Fatal("failed transaction exposed success", result, err)
			}
			if store.events[len(store.events)-1] != "rollback" {
				t.Fatal(store.events)
			}
		})
	}
	store, menus := newMenuServiceFixture()
	expected := store.account.Identity
	store.account.Status = "disabled"
	if _, err := menus.ListMenus(context.Background(), expected); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(store.events, []string{"begin-read", "account", "rollback"}) {
		t.Fatal("denied identity reached business reads", store.events)
	}
}

func TestAuthorizationInputFailureDoesNotBeginTransaction(t *testing.T) {
	store, menus := newMenuServiceFixture()
	if _, err := menus.CreateMenu(context.Background(), store.account.Identity, domain.NewMenu{}, "request"); !errors.Is(err, domain.ErrInput) {
		t.Fatal(err)
	}
	if len(store.events) != 0 {
		t.Fatal("invalid input opened transaction")
	}
	disabled := NewMenuService(nil)
	if _, err := disabled.ListMenus(context.Background(), domain.Identity{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestResourceQueriesShareAuthorizationBoundary(t *testing.T) {
	store, menus := newMenuServiceFixture()
	executor := menus.authorization
	ctx, actor := context.Background(), store.account.Identity
	page := domain.PageQuery{Page: 1, PageSize: 20}
	roles, err := NewRoleService(executor).ListRoles(ctx, actor, page)
	if err != nil || roles.Total != 1 {
		t.Fatal(roles, err)
	}
	apis, err := NewPermissionCatalog(executor).ListAPIs(ctx, actor, page)
	if err != nil || apis.Total != 1 {
		t.Fatal(apis, err)
	}
	want := []string{"begin-read", "account", "policy", "commit", "begin-read", "account", "policy", "commit"}
	if !reflect.DeepEqual(store.events, want) || store.audit != nil || store.version != 0 {
		t.Fatal("query bypassed read-only authorization boundary", store.events)
	}
}
