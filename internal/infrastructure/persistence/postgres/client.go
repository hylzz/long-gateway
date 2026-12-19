package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hylzz/long-gateway/config"
)

// New connects to PostgreSQL and returns a pool ready for use. The caller is
// responsible for closing it (see Close) on shutdown. Returns nil when postgres
// is disabled.
func New(ctx context.Context, cfg *config.Server) (*pgxpool.Pool, error) {
	if !cfg.System.UsePostgres {
		return nil, nil
	}
	pc, err := pgxpool.ParseConfig(cfg.Postgres.DSN())
	if err != nil {
		return nil, fmt.Errorf("failed to parse postgres dsn: %w", err)
	}
	if cfg.Postgres.MaxConns > 0 {
		pc.MaxConns = cfg.Postgres.MaxConns
	}
	if cfg.Postgres.MinConns > 0 {
		pc.MinConns = cfg.Postgres.MinConns
	}
	if cfg.Postgres.ConnectTimeoutMs > 0 {
		pc.ConnConfig.ConnectTimeout = time.Duration(cfg.Postgres.ConnectTimeoutMs) * time.Millisecond
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("failed to connect postgres: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("failed to ping postgres: %w", err)
	}
	return pool, nil
}

// Close closes the postgres pool. Safe to call on a nil pool.
func Close(pool *pgxpool.Pool) {
	if pool == nil {
		return
	}
	pool.Close()
}
