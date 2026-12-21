package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// adminAuthLock 串行化管理员身份、凭证和后续授权写入；必须先于账号及版本行锁获取。
const adminAuthLock int64 = 7264938102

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

// ByUsername 按唯一登录名查询账号；未找到返回 ErrInvalid，与登录密码错误使用相同错误。
func (r *AdminRepository) ByUsername(ctx context.Context, username string) (domain.Account, error) {
	return scanAccount(r.pool.QueryRow(ctx, accountQuery+"WHERE u.username = $1", username))
}

// ByID 用一条 SQL 读取账号的当前角色、客户及部门归属、凭证版本、全局会话失效版本和授权版本。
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

var _ domain.Repository = (*AdminRepository)(nil)
var _ domain.IdentityStore = (*authorizationStore)(nil)
var _ domain.SessionEpochStore = (*AdminRepository)(nil)

// ExistsUsername 只读取存在性，不过滤禁用或软删除状态，防止初始化覆盖既有身份。
func (r *AdminRepository) ExistsUsername(ctx context.Context, username string) (bool, error) {
	return usernameExists(ctx, r.pool, username)
}

// WithinIdentityTransaction 执行账号初始化或改密事务，与账号、角色及菜单修改采用相同加锁顺序。
func (r *AdminRepository) WithinIdentityTransaction(ctx context.Context, run func(domain.IdentityStore) error) error {
	return withinAuthorizationTransaction(ctx, r.pool, true, func(store *authorizationStore) error {
		return run(store)
	})
}

// AdvanceSessionEpoch 原子递增 session_epoch，使此前的全部登录会话失效；调用方必须先停止所有实例的登录及认证流量。
func (r *AdminRepository) AdvanceSessionEpoch(ctx context.Context) error {
	tag, err := r.pool.Exec(ctx, "UPDATE meta.config_revision SET session_epoch=session_epoch+1, updated_at=now() WHERE id=1")
	if err != nil || tag.RowsAffected() != 1 {
		return domain.ErrUnavailable
	}
	return nil
}

type rowQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func usernameExists(ctx context.Context, query rowQueryer, username string) (bool, error) {
	var exists bool
	err := query.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM auth.admin_users WHERE username=$1)", username).Scan(&exists)
	if err != nil {
		return false, domain.ErrUnavailable
	}
	return exists, nil
}

func (s *authorizationStore) ExistsUsername(ctx context.Context, username string) (bool, error) {
	return usernameExists(ctx, s.tx, username)
}

func (s *authorizationStore) RoleByCode(ctx context.Context, code string) (domain.Role, error) {
	return scanRole(s.tx.QueryRow(ctx, "SELECT "+roleColumns+" FROM auth.roles WHERE code=$1", code))
}

func (s *authorizationStore) InsertAccount(ctx context.Context, account domain.Account) error {
	_, err := s.tx.Exec(ctx, `INSERT INTO auth.admin_users
		(id,username,password_hash,role_id,role_scope,must_change_password,status)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		account.ID, account.Username, account.PasswordHash, account.RoleID, account.Scope, account.MustChangePassword, account.Status)
	return err
}

func (s *authorizationStore) UpdatePassword(ctx context.Context, id, hash string) error {
	return changed(s.tx.Exec(ctx, `UPDATE auth.admin_users SET password_hash=$2, must_change_password=false,
		credential_version=credential_version+1, version=version+1, updated_at=now() WHERE id=$1`, id, hash))
}
