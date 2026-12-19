package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/hylzz/long-gateway/config"
)

func TestParseErrorDoesNotExposePassword(t *testing.T) {
	const password = "private-database-password"
	cfg := &config.Server{
		System: config.System{UsePostgres: true},
		Postgres: config.Postgres{
			Port: "invalid-port", Username: "gateway", Password: password,
		},
	}
	pool, err := New(context.Background(), cfg)
	if pool != nil {
		pool.Close()
		t.Fatal("invalid connection configuration created a pool")
	}
	if err == nil || strings.Contains(err.Error(), password) {
		t.Fatalf("expected sanitized postgres error, got %v", err)
	}
}
