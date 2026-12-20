package postgres

import (
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

const migrationLock int64 = 7264938101

// migration 是随二进制发布的不可变 SQL 版本；只能在列表末尾新增。
type migration struct {
	version  int64
	name     string
	sql      string
	checksum string
}

func migrations() []migration {
	names := []string{"0001_admin_identity.sql", "0002_admin_events.sql", "0003_admin_permissions.sql", "0004_admin_menus.sql"}
	result := make([]migration, 0, len(names))
	for i, name := range names {
		raw, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			panic("embedded migration missing")
		}
		result = append(result, migration{version: int64(i + 1), name: name, sql: string(raw), checksum: fmt.Sprintf("%x", sha256.Sum256(raw))})
	}
	return result
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func appliedMigrations(ctx context.Context, q queryer) ([]migration, error) {
	rows, err := q.Query(ctx, "SELECT version, name, checksum FROM public.schema_migrations ORDER BY version")
	if err != nil {
		return nil, fmt.Errorf("read schema version (run explicit migration first): %w", err)
	}
	defer rows.Close()
	var applied []migration
	for rows.Next() {
		var m migration
		if err := rows.Scan(&m.version, &m.name, &m.checksum); err != nil {
			return nil, err
		}
		applied = append(applied, m)
	}
	return applied, rows.Err()
}

func verifyMigrations(applied, expected []migration) error {
	if len(applied) > len(expected) {
		return fmt.Errorf("database schema is newer than this binary")
	}
	for i, m := range applied {
		if m.version != expected[i].version || m.name != expected[i].name || m.checksum != expected[i].checksum {
			return fmt.Errorf("migration history mismatch at version %d", i+1)
		}
	}
	return nil
}

// CheckSchema 只读检查完整版本及校验和；普通服务启动不执行 DDL。
func CheckSchema(ctx context.Context, pool *pgxpool.Pool) error {
	applied, err := appliedMigrations(ctx, pool)
	if err != nil {
		return err
	}
	expected := migrations()
	if err := verifyMigrations(applied, expected); err != nil {
		return err
	}
	if len(applied) != len(expected) {
		return fmt.Errorf("database schema is behind this binary; run migration first")
	}
	return nil
}

// Migrate 在固定连接上串行执行 SQL；每个版本与成功记录同事务提交，失败停止且不自动回滚历史版本。
func Migrate(ctx context.Context, pool *pgxpool.Pool) (result error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	locked := false
	// 清理使用独立短上下文；解锁失败时销毁连接，绝不把带会话锁的连接放回池。
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		var cleanupErr error
		if locked {
			var unlocked bool
			cleanupErr = conn.QueryRow(cleanup, "SELECT pg_advisory_unlock($1)", migrationLock).Scan(&unlocked)
			if cleanupErr == nil && !unlocked {
				cleanupErr = fmt.Errorf("migration lock was lost")
			}
		}
		if cleanupErr == nil {
			_, cleanupErr = conn.Exec(cleanup, "RESET lock_timeout; RESET statement_timeout")
		}
		if cleanupErr != nil {
			_ = conn.Conn().Close(cleanup)
			if result == nil {
				result = fmt.Errorf("clean up migration connection: %w", cleanupErr)
			}
		}
	}()
	if _, err = conn.Exec(ctx, "SET lock_timeout = '5s'; SET statement_timeout = '60s'"); err != nil {
		return err
	}
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		// 获取锁的响应也可能丢失；关闭该连接以释放任何不确定的会话锁。
		_ = conn.Conn().Close(ctx)
		return err
	}
	locked = true
	if _, err = conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.schema_migrations (
		version bigint PRIMARY KEY CHECK (version > 0), name varchar(128) NOT NULL,
		checksum varchar(64) NOT NULL, applied_at timestamptz NOT NULL DEFAULT now(),
		execution_ms bigint NOT NULL CHECK (execution_ms >= 0))`); err != nil {
		return err
	}
	applied, err := appliedMigrations(ctx, conn)
	if err != nil {
		return err
	}
	expected := migrations()
	if err = verifyMigrations(applied, expected); err != nil {
		return err
	}
	for _, m := range expected[len(applied):] {
		if err = applyMigration(ctx, conn, m); err != nil {
			return fmt.Errorf("apply migration %s: %w", m.name, err)
		}
	}
	return nil
}

func applyMigration(ctx context.Context, conn *pgxpool.Conn, m migration) error {
	started := time.Now()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err = tx.Exec(ctx, m.sql); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO public.schema_migrations (version, name, checksum, execution_ms) VALUES ($1,$2,$3,$4)", m.version, m.name, m.checksum, time.Since(started).Milliseconds()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
