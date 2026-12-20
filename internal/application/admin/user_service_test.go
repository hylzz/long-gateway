package admin

import (
	"context"
	"errors"
	"reflect"
	"testing"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

func (s *memoryAuthorization) InsertUser(_ context.Context, id string, input domain.NewUser, scope string) error {
	if err := s.step("insert-user"); err != nil {
		return err
	}
	s.created = input
	s.user = domain.ManagedUser{Identity: domain.Identity{ID: id, Username: input.Username, RoleID: input.RoleID, Scope: scope}, Version: 1}
	return nil
}

func (s *memoryAuthorization) User(context.Context, domain.UserScope, string) (domain.ManagedUser, error) {
	return s.user, s.step("user")
}

type creationPasswords struct {
	passwordsStub
	store *memoryAuthorization
	err   error
}

func (p creationPasswords) Hash(string) (string, error) {
	p.store.events = append(p.store.events, "hash")
	return "stored-hash", p.err
}

func TestUserServiceHashesBeforeTransactionWithoutMutatingInput(t *testing.T) {
	store, menus := newMenuServiceFixture()
	users := NewUserService(menus.authorization, creationPasswords{store: store})
	input := domain.NewUser{Username: "new-admin", Password: "StrongPass123!", RoleID: testRoleID}
	before := input
	user, err := users.CreateUser(context.Background(), store.account.Identity, input, "request-user")
	if err != nil || user.ID == "" || user.Username != input.Username {
		t.Fatal(user, err)
	}
	if input != before || store.created.Password != "" || store.created.PasswordHash != "stored-hash" {
		t.Fatal("plaintext reached storage or caller input changed")
	}
	want := []string{"hash", "begin-write", "account", "policy", "insert-user", "user", "policy", "active-roles", "advance", "audit", "commit"}
	if !reflect.DeepEqual(store.events, want) {
		t.Fatal(store.events)
	}
	if store.audit == nil || store.audit.Action != string(domain.CreateUser) || store.audit.ResourceType != "admin_user" || store.audit.ResourceID != user.ID {
		t.Fatal("user creation audit missing")
	}
}

func TestUserServiceRejectsBeforeOpeningTransaction(t *testing.T) {
	for _, failure := range []string{"input", "hash", "busy", "disabled"} {
		t.Run(failure, func(t *testing.T) {
			store, menus := newMenuServiceFixture()
			passwords := creationPasswords{store: store}
			input := domain.NewUser{Username: "new-admin", Password: "StrongPass123!", RoleID: testRoleID}
			want := domain.ErrInput
			if failure == "input" {
				input.Password = "short"
			}
			if failure == "hash" {
				passwords.err, want = errors.New("hash unavailable"), domain.ErrUnavailable
			}
			users := NewUserService(menus.authorization, passwords)
			if failure == "busy" {
				want = domain.ErrBusy
				for i := 0; i < cap(users.passwordSlots); i++ {
					users.passwordSlots <- struct{}{}
				}
			}
			if failure == "disabled" {
				users, want = NewUserService(nil, nil), domain.ErrUnavailable
			}
			if _, err := users.CreateUser(context.Background(), store.account.Identity, input, "request"); !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			var wantEvents []string
			if failure == "hash" {
				wantEvents = []string{"hash"}
				if len(users.passwordSlots) != 0 {
					t.Fatal("failed hash leaked a password slot")
				}
			}
			if !reflect.DeepEqual(store.events, wantEvents) {
				t.Fatal("rejected creation reached transaction", store.events)
			}
		})
	}
}
