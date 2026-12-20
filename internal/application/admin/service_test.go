package admin

import (
	"context"
	"testing"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

type repositoryStub struct {
	first   domain.Account
	current domain.Account
	err     error
}

func (r repositoryStub) ByUsername(context.Context, string) (domain.Account, error) {
	return r.first, r.err
}
func (r repositoryStub) ByID(context.Context, string) (domain.Account, error) {
	return r.current, r.err
}

type sessionsStub struct {
	created int
	err     error
}

func (s *sessionsStub) Create(context.Context, domain.Session) error { s.created++; return s.err }
func (s *sessionsStub) Get(context.Context, string, string) (domain.Session, error) {
	return domain.Session{}, s.err
}

type tokensStub struct{}

func (tokensStub) Sign(domain.Claims) (string, error)  { return "signed-token", nil }
func (tokensStub) Parse(string) (domain.Claims, error) { return domain.Claims{}, nil }

type passwordsStub struct{ valid bool }

func (p passwordsStub) Verify(string, string) bool { return p.valid }

func TestLoginOnlyReturnsTokenAfterRecheckAndSessionWrite(t *testing.T) {
	account := domain.Account{Identity: domain.Identity{ID: "user", CredentialVersion: 1, SessionEpoch: 1}, PasswordHash: "hash", Status: "active"}
	changed := account
	changed.CredentialVersion++
	disabled := account
	disabled.Status = "disabled"
	for _, tc := range []struct {
		name                  string
		repo                  repositoryStub
		passwordOK            bool
		sessionErr, errorWant error
		writes                int
	}{
		{"success", repositoryStub{first: account, current: account}, true, nil, nil, 1},
		{"password error", repositoryStub{first: account, current: account}, false, nil, domain.ErrInvalid, 0},
		{"changed during verification", repositoryStub{first: account, current: changed}, true, nil, domain.ErrInvalid, 0},
		{"disabled during verification", repositoryStub{first: account, current: disabled}, true, nil, domain.ErrInvalid, 0},
		{"store unavailable", repositoryStub{err: domain.ErrUnavailable}, true, nil, domain.ErrUnavailable, 0},
		{"session unavailable", repositoryStub{first: account, current: account}, true, domain.ErrUnavailable, domain.ErrUnavailable, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := &sessionsStub{err: tc.sessionErr}
			service := New(tc.repo, sessions, tokensStub{}, passwordsStub{tc.passwordOK}, 30*time.Minute, 12*time.Hour, 5*time.Minute)
			token, _, err := service.Login(context.Background(), "admin", "password")
			if err != tc.errorWant || sessions.created != tc.writes {
				t.Fatalf("error=%v writes=%d", err, sessions.created)
			}
			if err != nil && token != "" {
				t.Fatal("token escaped failed login")
			}
			if err == nil && token == "" {
				t.Fatal("successful login did not return token")
			}
		})
	}
}

func TestLoginWorkIsBounded(t *testing.T) {
	service := New(repositoryStub{}, &sessionsStub{}, tokensStub{}, passwordsStub{}, time.Minute, time.Hour, 10*time.Second)
	for i := 0; i < cap(service.passwordSlots); i++ {
		service.passwordSlots <- struct{}{}
	}
	if _, _, err := service.Login(context.Background(), "admin", "password"); err != domain.ErrBusy {
		t.Fatalf("got %v", err)
	}
}

func (r repositoryStub) ChangePassword(context.Context, domain.Identity, string, string, string) error {
	return r.err
}
func (s *sessionsStub) Rotate(_ context.Context, _, next domain.Session) (domain.Session, error) {
	return next, s.err
}
func (s *sessionsStub) Delete(context.Context, string, string) error { return s.err }
func (p passwordsStub) Hash(string) (string, error)                  { return "hash", nil }
