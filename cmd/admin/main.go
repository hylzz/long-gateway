// Command admin 执行数据库迁移或使全部登录会话失效，不启动 HTTP 服务。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	adminapp "github.com/hylzz/long-gateway/internal/application/admin"
	configloader "github.com/hylzz/long-gateway/internal/infrastructure/config"
	"github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
)

func main() {
	if err := run(); err != nil {
		// 驱动异常可能携带连接信息，命令行不输出原始底层错误。
		fmt.Fprintln(os.Stderr, "admin operation failed:", err)
		os.Exit(1)
	}
}

func run() error {
	path := flag.String("c", "", "configuration path")
	action := flag.String("action", "migrate", "migrate or invalidate-sessions")
	flag.Parse()
	if *action != "migrate" && *action != "invalidate-sessions" {
		return fmt.Errorf("unknown action")
	}
	cfg, err := configloader.Load(*path)
	if err != nil {
		return fmt.Errorf("invalid configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := postgres.New(ctx, cfg)
	if err != nil || pool == nil {
		return fmt.Errorf("PostgreSQL must be enabled with valid configuration")
	}
	defer pool.Close()
	switch *action {
	case "migrate":
		if err := postgres.Migrate(ctx, pool); err != nil {
			return fmt.Errorf("migration failed; check connectivity, schema permissions, migration history and retry; no automatic down")
		}
	case "invalidate-sessions":
		if err := postgres.CheckSchema(ctx, pool); err != nil {
			return fmt.Errorf("schema validation failed")
		}
		if err := adminapp.InvalidateSessions(ctx, postgres.NewAdminRepository(pool)); err != nil {
			return fmt.Errorf("session epoch update failed; keep management traffic stopped")
		}
	}
	fmt.Println("ok:", *action)
	return nil
}
