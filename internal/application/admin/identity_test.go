package admin

import (
	"context"
	"errors"
	"reflect"
	"testing"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// identityMemory 保存修改前的数据副本，用于验证账号初始化和改密失败时能否回滚；不模拟 SQL 或密码算法。
type identityMemory struct {
	domain.Repository
	store         identityStore
	events        []string
	outsideExists bool
	commitError   bool
}

type identityStore struct {
	domain.IdentityStore
	owner   *identityMemory
	exists  bool
	role    domain.Role
	account domain.Account
	version int
	audit   *domain.AuditEvent
	failAt  string
}

func newIdentityMemory() *identityMemory {
	repo := &identityMemory{}
	repo.store = identityStore{owner: repo, role: domain.BootstrapRole("role")}
	return repo
}

func (r *identityMemory) ExistsUsername(context.Context, string) (bool, error) {
	r.events = append(r.events, "exists-outside")
	return r.outsideExists, nil
}

func (r *identityMemory) WithinIdentityTransaction(ctx context.Context, run func(domain.IdentityStore) error) error {
	before := r.store
	r.events = append(r.events, "begin")
	err := run(&r.store)
	if err == nil && r.commitError {
		err = domain.ErrUnavailable
	}
	if err != nil {
		r.store = before
		r.events = append(r.events, "rollback")
		return err
	}
	r.events = append(r.events, "commit")
	return nil
}

func (s *identityStore) step(name string) error {
	s.owner.events = append(s.owner.events, name)
	if s.failAt == name {
		return domain.ErrUnavailable
	}
	return nil
}
func (s *identityStore) ExistsUsername(context.Context, string) (bool, error) {
	return s.exists, s.step("exists-inside")
}
func (s *identityStore) RoleByCode(context.Context, string) (domain.Role, error) {
	if err := s.step("role"); err != nil {
		return domain.Role{}, err
	}
	if s.role.ID == "" {
		return domain.Role{}, domain.ErrNotFound
	}
	return s.role, nil
}
func (s *identityStore) InsertRole(_ context.Context, role domain.Role) (domain.Role, error) {
	if err := s.step("insert-role"); err != nil {
		return domain.Role{}, err
	}
	s.role = role
	return role, nil
}
func (s *identityStore) InsertAccount(_ context.Context, account domain.Account) error {
	if err := s.step("insert-account"); err != nil {
		return err
	}
	s.account, s.exists = account, true
	return nil
}
func (s *identityStore) Account(context.Context, string) (domain.Account, error) {
	return s.account, s.step("account")
}
func (s *identityStore) UpdatePassword(_ context.Context, _, hash string) error {
	if err := s.step("password"); err != nil {
		return err
	}
	s.account.PasswordHash = hash
	s.account.MustChangePassword = false
	s.account.CredentialVersion++
	return nil
}
func (s *identityStore) AdvanceAuthorization(context.Context) error {
	if err := s.step("advance"); err != nil {
		return err
	}
	s.version++
	return nil
}
func (s *identityStore) AppendAudit(_ context.Context, event domain.AuditEvent) error {
	if err := s.step("audit"); err != nil {
		return err
	}
	s.audit = &event
	return nil
}

type bootstrapPasswords struct {
	passwordsStub
	hashes int
}

func (p *bootstrapPasswords) Hash(string) (string, error) {
	p.hashes++
	return "bootstrap-hash", nil
}

func TestBootstrapUsesApplicationTransaction(t *testing.T) {
	repo := newIdentityMemory()
	repo.store.role = domain.Role{}
	passwords := &bootstrapPasswords{}
	if err := BootstrapAdmin(context.Background(), repo, passwords, "admin", "initial long password"); err != nil {
		t.Fatal(err)
	}
	if !repo.store.account.MustChangePassword || repo.store.account.PasswordHash != "bootstrap-hash" ||
		!repo.store.role.Builtin || repo.store.version != 1 {
		t.Fatal("invalid initial identity")
	}
	want := []string{"exists-outside", "begin", "exists-inside", "role", "insert-role", "insert-account", "advance", "commit"}
	if !reflect.DeepEqual(repo.events, want) {
		t.Fatal(repo.events)
	}
	// 既有账号不再要求密码，也不得触发哈希或覆盖状态。
	repo.outsideExists = true
	repo.events = nil
	if err := BootstrapAdmin(context.Background(), repo, passwords, "admin", ""); err != nil ||
		passwords.hashes != 1 || !reflect.DeepEqual(repo.events, []string{"exists-outside"}) {
		t.Fatal("existing account was rewritten", err, repo.events)
	}
}

func TestBootstrapRecheckAndRollback(t *testing.T) {
	repo := newIdentityMemory()
	repo.store.exists = true
	if err := BootstrapAdmin(context.Background(), repo, &bootstrapPasswords{}, "admin", "initial long password"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.events, []string{"exists-outside", "begin", "exists-inside", "commit"}) {
		t.Fatal("concurrent bootstrap was not rechecked", repo.events)
	}
	for _, failure := range []string{"insert-account", "advance", "commit", "invalid-role"} {
		t.Run(failure, func(t *testing.T) {
			repo := newIdentityMemory()
			repo.store.failAt = failure
			repo.commitError = failure == "commit"
			if failure == "invalid-role" {
				repo.store.role.Scope = domain.ScopeTenant
			}
			if err := BootstrapAdmin(context.Background(), repo, &bootstrapPasswords{}, "admin", "initial long password"); err == nil {
				t.Fatal("bootstrap unexpectedly succeeded")
			}
			if repo.store.exists || repo.store.account.ID != "" || repo.store.version != 0 || repo.events[len(repo.events)-1] != "rollback" {
				t.Fatal("partial bootstrap escaped rollback")
			}
		})
	}
}

func TestPasswordChangeTransactionAndAudit(t *testing.T) {
	original := domain.Account{Identity: domain.Identity{ID: "user", Username: "admin", RoleID: "role",
		Scope: domain.ScopePlatform, CredentialVersion: 1, SessionEpoch: 1, AuthVersion: 1, MustChangePassword: true},
		PasswordHash: "old", Status: "active"}
	for _, failure := range []string{"", "password", "advance", "audit", "commit", "stale"} {
		t.Run(failure, func(t *testing.T) {
			repo := newIdentityMemory()
			repo.store.account, repo.store.failAt, repo.commitError = original, failure, failure == "commit"
			if failure == "stale" {
				repo.store.account.CredentialVersion++
			}
			before := repo.store.account
			service := &AuthService{repo: repo}
			err := service.changePassword(context.Background(), original, "new", "request-password")
			if failure != "" {
				if err == nil || repo.store.account != before || repo.store.version != 0 || repo.store.audit != nil {
					t.Fatal("failed change escaped rollback", err)
				}
				if failure == "stale" && !errors.Is(err, domain.ErrInvalid) {
					t.Fatal("stale identity not rejected", err)
				}
				return
			}
			if err != nil || repo.store.account.PasswordHash != "new" || repo.store.account.MustChangePassword ||
				repo.store.account.CredentialVersion != 2 || repo.store.version != 1 {
				t.Fatal("password transition missing", err)
			}
			audit := repo.store.audit
			if audit == nil || audit.Action != "admin.password_changed" || audit.RequestID != "request-password" ||
				!reflect.DeepEqual(audit.Before, map[string]bool{"must_change_password": true}) ||
				!reflect.DeepEqual(audit.After, map[string]bool{"must_change_password": false}) {
				t.Fatal("unsafe or missing audit", audit)
			}
			want := []string{"begin", "account", "password", "advance", "audit", "commit"}
			if !reflect.DeepEqual(repo.events, want) {
				t.Fatal(repo.events)
			}
		})
	}
}
