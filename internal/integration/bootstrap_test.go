package integration_test

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	application "github.com/hylzz/long-gateway/internal/application/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/auth"
	"github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
)

// bootstrapAdmin 调用启动流程使用的同一个管理员初始化函数，不在测试中绕过服务直接写入初始账号。
func bootstrapAdmin(ctx context.Context, pool *pgxpool.Pool, username, password string) error {
	passwords, err := auth.NewPasswords()
	if err != nil {
		return err
	}
	return application.BootstrapAdmin(ctx, postgres.NewAdminRepository(pool), passwords, username, password)
}
