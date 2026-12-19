package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hylzz/long-gateway/config"
)

// New 创建连接池但不验证连接；调用方负责在启动时 Ping，并在停止时 Close。
// PostgreSQL 关闭时返回 nil。
func New(ctx context.Context, cfg *config.Server) (*pgxpool.Pool, error) {
	if !cfg.System.UsePostgres {
		return nil, nil
	}
	pc, err := pgxpool.ParseConfig(cfg.Postgres.DSN())
	if err != nil {
		// 驱动解析异常会回显完整 DSN，不能把含密码的错误传给启动日志。
		return nil, fmt.Errorf("invalid postgres connection configuration")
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
	return pool, nil
}

// Close 关闭连接池，允许传入 nil。
func Close(pool *pgxpool.Pool) {
	if pool == nil {
		return
	}
	pool.Close()
}
