package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AuthorizationRepository 为账号、角色和菜单操作提供数据库事务，不选择执行哪项业务，也不判断业务权限。
type AuthorizationRepository struct{ pool *pgxpool.Pool }

// NewAuthorizationRepository 接收已有连接池；本仓储不构建角色权限策略。
func NewAuthorizationRepository(pool *pgxpool.Pool) *AuthorizationRepository {
	return &AuthorizationRepository{pool: pool}
}

type authorizationStore struct{ tx pgx.Tx }

var _ domain.AuthorizationTransactions = (*AuthorizationRepository)(nil)
var _ domain.AuthorizationStore = (*authorizationStore)(nil)

// WithinTransaction 根据 write 选择只读或写事务，设置超时并执行回调，最后提交或回滚；写事务先加授权锁，再锁定会话失效版本行。
func (r *AuthorizationRepository) WithinTransaction(ctx context.Context, write bool, run func(domain.AuthorizationStore) error) error {
	return withinAuthorizationTransaction(ctx, r.pool, write, func(store *authorizationStore) error {
		return run(store)
	})
}

// withinAuthorizationTransaction 供账号初始化、改密和资源管理共用，保证写入时先取得授权锁，再锁定 session_epoch 所在行；读写对象只能在回调内使用。
func withinAuthorizationTransaction(ctx context.Context, pool *pgxpool.Pool, write bool, run func(*authorizationStore) error) error {
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	if write {
		opts = pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadWrite}
	}
	tx, err := pool.BeginTx(ctx, opts)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if _, err = tx.Exec(ctx, "SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='3s'"); err != nil {
		return authorizationError(err)
	}
	if write {
		if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", adminAuthLock); err != nil {
			return authorizationError(err)
		}
		// 读取账号和权限前先锁定 session_epoch 所在行，阻止全局会话失效操作在权限检查后、提交前改变该版本。
		var epoch int64
		if err = tx.QueryRow(ctx, "SELECT session_epoch FROM meta.config_revision WHERE id=1 FOR UPDATE").Scan(&epoch); err != nil {
			return authorizationError(err)
		}
	}
	if err = run(&authorizationStore{tx: tx}); err != nil {
		return authorizationError(err)
	}
	return authorizationError(tx.Commit(ctx))
}

func (s *authorizationStore) Account(ctx context.Context, id string) (domain.Account, error) {
	return scanAccount(s.tx.QueryRow(ctx, accountQuery+"WHERE u.id=$1", id))
}
func (s *authorizationStore) PolicyData(ctx context.Context) (domain.PolicyData, error) {
	return loadPolicy(ctx, s.tx)
}
func (s *authorizationStore) OrgSubtree(ctx context.Context, tenantID, orgID string) ([]string, error) {
	return loadSubtree(ctx, s.tx, tenantID, orgID)
}
func (s *authorizationStore) OrgTenant(ctx context.Context, id string) (string, error) {
	var tenant string
	err := s.tx.QueryRow(ctx, "SELECT tenant_id::text FROM meta.orgs WHERE id=$1", id).Scan(&tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return tenant, err
}
func (s *authorizationStore) ActivePlatformRoles(ctx context.Context) ([]string, error) {
	rows, err := s.tx.Query(ctx, `SELECT DISTINCT role_id::text FROM auth.admin_users WHERE role_scope='platform' AND status='active' AND deleted_at IS NULL LIMIT 1025`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if len(ids) > 1024 {
		return nil, domain.ErrUnavailable
	}
	return ids, rows.Err()
}
func (s *authorizationStore) AdvanceAuthorization(ctx context.Context) error {
	_, err := s.tx.Exec(ctx, "UPDATE meta.config_revision SET auth_version=auth_version+1,updated_at=now() WHERE id=1")
	return err
}
func (s *authorizationStore) AppendAudit(ctx context.Context, event domain.AuditEvent) error {
	before, after := []byte("{}"), []byte("{}")
	var err error
	if event.Before != nil {
		before, err = json.Marshal(event.Before)
		if err != nil {
			return domain.ErrUnavailable
		}
	}
	if event.After != nil {
		after, err = json.Marshal(event.After)
		if err != nil {
			return domain.ErrUnavailable
		}
	}
	_, err = s.tx.Exec(ctx, `INSERT INTO audit.admin_events
 (id,request_id,actor_user_id,actor_username,tenant_id,org_id,action,resource_type,resource_id,before_safe,after_safe)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, uuid.NewString(), event.RequestID, event.Actor.ID, event.Actor.Username, event.TenantID, event.OrgID, event.Action, event.ResourceType, event.ResourceID, before, after)
	// 审计约束失败是存储故障，不能被通用约束映射误判为调用方输入错误。
	if err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

// changed 将条件写入未命中映射为乐观版本冲突。
func changed(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrConflict
	}
	return nil
}

func authorizationError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{domain.ErrInvalid, domain.ErrInput, domain.ErrForbidden, domain.ErrNotFound, domain.ErrConflict, domain.ErrUnavailable} {
		if errors.Is(err, known) {
			return known
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "23503":
			return domain.ErrConflict
		case "23514", "22001":
			return domain.ErrInput
		}
	}
	return domain.ErrUnavailable
}

const roleColumns = `id::text,code,name,scope,parent_id::text,delegatable,is_builtin,default_router,version,created_at,updated_at`

func scanRole(row pgx.Row) (domain.Role, error) {
	var r domain.Role
	err := row.Scan(&r.ID, &r.Code, &r.Name, &r.Scope, &r.ParentID, &r.Delegatable, &r.Builtin, &r.DefaultRouter, &r.Version, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, domain.ErrNotFound
	}
	return r, err
}

func loadPolicy(ctx context.Context, tx pgx.Tx) (domain.PolicyData, error) {
	var data domain.PolicyData
	if err := tx.QueryRow(ctx, "SELECT auth_version FROM meta.config_revision WHERE id=1").Scan(&data.Version); err != nil {
		return data, err
	}
	rows, err := tx.Query(ctx, "SELECT "+roleColumns+" FROM auth.roles ORDER BY id LIMIT 1025")
	if err != nil {
		return data, err
	}
	for rows.Next() {
		role, err := scanRole(rows)
		if err != nil {
			rows.Close()
			return data, err
		}
		data.Roles = append(data.Roles, role)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return data, err
	}
	if len(data.Roles) > 1024 {
		return data, domain.ErrUnavailable
	}
	rows, err = tx.Query(ctx, "SELECT id::text,path,method,group_name,description FROM auth.api_permissions ORDER BY id LIMIT 257")
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var p domain.Permission
		if err = rows.Scan(&p.ID, &p.Path, &p.Method, &p.Group, &p.Description); err != nil {
			rows.Close()
			return data, err
		}
		data.Permissions = append(data.Permissions, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return data, err
	}
	if len(data.Permissions) > 256 {
		return data, domain.ErrUnavailable
	}
	rows, err = tx.Query(ctx, "SELECT role_id::text,permission_id::text FROM auth.role_permissions ORDER BY role_id,permission_id LIMIT 16385")
	if err != nil {
		return data, err
	}
	for rows.Next() {
		var grant domain.RolePermission
		if err = rows.Scan(&grant.RoleID, &grant.PermissionID); err != nil {
			rows.Close()
			return data, err
		}
		data.Grants = append(data.Grants, grant)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return data, err
	}
	if len(data.Grants) > 16384 {
		return data, domain.ErrUnavailable
	}
	return data, nil
}
