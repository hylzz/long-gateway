package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/auth"
)

// AdminRepository 从 PG 在线读取身份及版本，不缓存账号安全状态。
type AdminRepository struct{ pool *pgxpool.Pool }

// NewAdminRepository 复用应用持有的连接池。
func NewAdminRepository(pool *pgxpool.Pool) *AdminRepository { return &AdminRepository{pool: pool} }

const accountQuery = `SELECT u.id::text, u.username, u.nickname, u.role_id::text, r.scope,
	u.tenant_id::text, u.org_id::text, u.must_change_password, u.credential_version,
	c.session_epoch, c.auth_version, u.password_hash, u.status, u.deleted_at
	FROM auth.admin_users u
	JOIN auth.roles r ON (r.id, r.scope) = (u.role_id, u.role_scope)
	LEFT JOIN meta.config_revision c ON c.id = 1 `

// ByUsername 查询唯一登录名，不存在与账号密码错误采用同一上层错误。
func (r *AdminRepository) ByUsername(ctx context.Context, username string) (domain.Account, error) {
	return scanAccount(r.pool.QueryRow(ctx, accountQuery+"WHERE u.username = $1", username))
}

// ByID 在一个语句快照中取得当前角色、归属、凭证和全局版本。
func (r *AdminRepository) ByID(ctx context.Context, id string) (domain.Account, error) {
	return scanAccount(r.pool.QueryRow(ctx, accountQuery+"WHERE u.id = $1", id))
}

func scanAccount(row pgx.Row) (domain.Account, error) {
	var a domain.Account
	err := row.Scan(&a.ID, &a.Username, &a.Nickname, &a.RoleID, &a.Scope,
		&a.TenantID, &a.OrgID, &a.MustChangePassword, &a.CredentialVersion,
		&a.SessionEpoch, &a.AuthVersion, &a.PasswordHash, &a.Status, &a.DeletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, domain.ErrInvalid
	}
	if err != nil || a.CredentialVersion < 1 || a.SessionEpoch < 1 || a.AuthVersion < 0 {
		return domain.Account{}, domain.ErrUnavailable
	}
	return a, nil
}

// BootstrapAdmin 仅首次创建种子账号；既有密码、角色及禁用/删除状态均保持不变。
// username 必须稳定；password 仅首次缺账号时要求显式提供。
func BootstrapAdmin(ctx context.Context, pool *pgxpool.Pool, username, password string) error {
	if !domain.ValidUsername(username) {
		return fmt.Errorf("admin.bootstrap-username must be a lowercase login identifier of 3 to 64 characters")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM auth.admin_users WHERE username=$1)", username).Scan(&exists); err != nil {
		return fmt.Errorf("check bootstrap account: %w", err)
	}
	if exists {
		return nil
	}
	// 昂贵哈希在事务外生成；锁内仍复查，避免并发初始化覆盖账号。
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='15s'"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(7264938102)); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM auth.admin_users WHERE username=$1)", username).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return tx.Commit(ctx)
	}
	var roleID string
	err = tx.QueryRow(ctx, `INSERT INTO auth.roles (id,code,name,scope,is_builtin)
		VALUES ($1,'platform-admin','平台管理员','platform',true)
		ON CONFLICT (code) DO NOTHING RETURNING id::text`, uuid.NewString()).Scan(&roleID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT id::text FROM auth.roles
			WHERE code='platform-admin' AND scope='platform' AND is_builtin AND NOT delegatable`).Scan(&roleID)
	}
	if err != nil {
		return fmt.Errorf("initialize platform role: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth.admin_users
		(id,username,password_hash,role_id,role_scope,must_change_password)
		VALUES ($1,$2,$3,$4,'platform',true)`, uuid.NewString(), username, hash, roleID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE meta.config_revision SET auth_version=auth_version+1, updated_at=now() WHERE id=1"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// InvalidateAdminSessions 在停止管理认证流量后推进持久代际，防止 Redis 恢复旧会话。
func InvalidateAdminSessions(ctx context.Context, pool *pgxpool.Pool) error {
	result, err := pool.Exec(ctx, "UPDATE meta.config_revision SET session_epoch=session_epoch+1, updated_at=now() WHERE id=1")
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return fmt.Errorf("missing session epoch")
	}
	return nil
}
