package integration_test

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	application "github.com/hylzz/long-gateway/internal/application/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/auth"
	"github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
)

// bootstrapAdmin 使集成测试与启动流程走同一应用入口，不直接以仓储执行初始化业务。
func bootstrapAdmin(ctx context.Context, pool *pgxpool.Pool, username, password string) error {
	passwords, err := auth.NewPasswords()
	if err != nil {
		return err
	}
	return application.BootstrapAdmin(ctx, postgres.NewAdminRepository(pool), passwords, username, password)
}
