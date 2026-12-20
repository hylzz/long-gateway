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

// ManagementRepository 将授权、范围检查和敏感变更置于同一 PostgreSQL 事务。
type ManagementRepository struct {
	pool  *pgxpool.Pool
	build domain.PolicyBuilder
}

// NewManagementRepository 注入连接池与只读策略构建器，不持有过期策略缓存。
func NewManagementRepository(pool *pgxpool.Pool, build domain.PolicyBuilder) *ManagementRepository {
	return &ManagementRepository{pool: pool, build: build}
}

type managementTx struct {
	tx     pgx.Tx
	actor  domain.Account
	data   domain.PolicyData
	policy domain.Policy
	orgIDs []string
	build  domain.PolicyBuilder
}

type operationResult struct {
	value  any
	id     string
	before any
	after  any
}

// Execute 每次在当前一致快照中授权；写入先取得全局授权锁，再检查版本和范围。
func (r *ManagementRepository) Execute(ctx context.Context, expected domain.Identity, cmd domain.Command) (any, error) {
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	if cmd.Operation.Writes() {
		opts = pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadWrite}
	}
	tx, err := r.pool.BeginTx(ctx, opts)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	result, err := r.execute(ctx, tx, expected, cmd)
	if err != nil {
		return nil, managementError(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, managementError(err)
	}
	return result, nil
}

func (r *ManagementRepository) execute(ctx context.Context, tx pgx.Tx, expected domain.Identity, cmd domain.Command) (any, error) {
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='3s'"); err != nil {
		return nil, err
	}
	if cmd.Operation.Writes() {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", adminAuthLock); err != nil {
			return nil, err
		}
		// 恢复门禁只更新版本行；提前锁定该行，避免授权后、提交前代际被推进。
		var epoch int64
		if err := tx.QueryRow(ctx, "SELECT session_epoch FROM meta.config_revision WHERE id=1 FOR UPDATE").Scan(&epoch); err != nil {
			return nil, err
		}
	}
	current, err := scanAccount(tx.QueryRow(ctx, accountQuery+"WHERE u.id=$1", expected.ID))
	if err != nil {
		return nil, err
	}
	// 授权版本可在认证后推进，随后加载当前完整策略；身份、凭证和归属改变则要求重新认证。
	expected.AuthVersion = current.AuthVersion
	if !current.Active() || current.MustChangePassword || !sameIdentity(current.Identity, expected) {
		return nil, domain.ErrInvalid
	}
	data, err := loadPolicy(ctx, tx)
	if err != nil {
		return nil, err
	}
	policy, err := r.build(data)
	if err != nil {
		return nil, err
	}
	method, path := cmd.Operation.Route()
	allowed, err := policy.Allows(current.RoleID, method, path)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, domain.ErrForbidden
	}
	m := &managementTx{tx: tx, actor: current, data: data, policy: policy, build: r.build}
	if current.Scope == domain.ScopeApp && cmd.Operation != domain.CurrentMenus {
		return nil, domain.ErrForbidden
	}
	if current.Scope == domain.ScopeOrg {
		m.orgIDs, err = loadSubtree(ctx, tx, *current.TenantID, *current.OrgID)
		if err != nil {
			return nil, err
		}
	}
	result, err := m.dispatch(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if !cmd.Operation.Writes() {
		return result.value, nil
	}
	// 变更后检查有效权限全集，不把 scope 名称当作可恢复平台管理权的证明。
	if err = m.protectPlatformAdministrator(ctx); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, "UPDATE meta.config_revision SET auth_version=auth_version+1,updated_at=now() WHERE id=1"); err != nil {
		return nil, err
	}
	before, err := json.Marshal(result.before)
	if err != nil {
		return nil, err
	}
	after, err := json.Marshal(result.after)
	if err != nil {
		return nil, err
	}
	resourceType := "role"
	switch cmd.Operation {
	case domain.CreateMenu, domain.UpdateMenu, domain.DeleteMenu:
		resourceType = "menu"
	}
	if cmd.Operation == domain.CreateUser || cmd.Operation == domain.UpdateUser || cmd.Operation == domain.DeleteUser {
		resourceType = "admin_user"
	}
	if result.before == nil {
		before = []byte("{}")
	}
	if result.after == nil {
		after = []byte("{}")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit.admin_events
 (id,request_id,actor_user_id,actor_username,tenant_id,org_id,action,resource_type,resource_id,before_safe,after_safe)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, uuid.NewString(), cmd.RequestID, current.ID, current.Username,
		auditTenant(result.value), auditOrg(result.value), string(cmd.Operation), resourceType, result.id, before, after); err != nil {
		// 审计约束失败属于服务故障，不能映射为调用者的输入错误。
		return nil, domain.ErrUnavailable
	}
	return result.value, nil
}

func auditTenant(value any) *string {
	if u, ok := value.(domain.ManagedUser); ok {
		return u.TenantID
	}
	return nil
}
func auditOrg(value any) *string {
	if u, ok := value.(domain.ManagedUser); ok {
		return u.OrgID
	}
	return nil
}

func managementError(err error) error {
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

func (m *managementTx) protectPlatformAdministrator(ctx context.Context) error {
	data, err := loadPolicy(ctx, m.tx)
	if err != nil {
		return err
	}
	policy, err := m.build(data)
	if err != nil {
		return err
	}
	rows, err := m.tx.Query(ctx, `SELECT DISTINCT role_id::text FROM auth.admin_users WHERE role_scope='platform' AND status='active' AND deleted_at IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	viable := false
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		if len(data.Permissions) > 0 && len(policy.PermissionIDs(id)) == len(data.Permissions) {
			viable = true
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if !viable {
		return domain.ErrConflict
	}
	return nil
}

func (m *managementTx) dispatch(ctx context.Context, c domain.Command) (operationResult, error) {
	switch c.Operation {
	case domain.ListUsers:
		return m.listUsers(ctx, c)
	case domain.GetUser:
		u, err := m.user(ctx, c.ID)
		return operationResult{value: u}, err
	case domain.CreateUser:
		return m.createUser(ctx, c)
	case domain.UpdateUser:
		return m.updateUser(ctx, c)
	case domain.DeleteUser:
		return m.deleteUser(ctx, c)
	case domain.ListRoles:
		return m.listRoles(c)
	case domain.GetRole:
		r, err := m.visibleRole(c.ID)
		return operationResult{value: r}, err
	case domain.CreateRole:
		return m.createRole(ctx, c)
	case domain.UpdateRole:
		return m.updateRole(ctx, c)
	case domain.DeleteRole:
		return m.deleteRole(ctx, c)
	case domain.GetPermissions:
		return m.getPermissions(c)
	case domain.SetPermissions:
		return m.setPermissions(ctx, c)
	case domain.ListMenus, domain.GetMenu, domain.CreateMenu, domain.UpdateMenu, domain.DeleteMenu, domain.GetRoleMenus, domain.SetRoleMenus, domain.CurrentMenus:
		return m.menuOperation(ctx, c)
	case domain.ListAPIs:
		return m.listAPIs(c)
	default:
		return operationResult{}, domain.ErrInput
	}
}

func subset(want, have []string) bool {
	set := make(map[string]bool, len(have))
	for _, id := range have {
		set[id] = true
	}
	for _, id := range want {
		if !set[id] {
			return false
		}
	}
	return true
}
func (m *managementTx) canDelegate(role domain.Role) bool {
	if !subset(m.policy.PermissionIDs(role.ID), m.policy.PermissionIDs(m.actor.RoleID)) {
		return false
	}
	switch m.actor.Scope {
	case domain.ScopePlatform:
		return true
	case domain.ScopeTenant:
		return role.Delegatable && role.Scope != domain.ScopePlatform
	case domain.ScopeOrg:
		return role.Delegatable && (role.Scope == domain.ScopeOrg || role.Scope == domain.ScopeApp)
	default:
		return false
	}
}
