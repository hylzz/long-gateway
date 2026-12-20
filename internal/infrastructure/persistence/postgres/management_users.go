package postgres

import (
	"context"
	"errors"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/jackc/pgx/v5"
)

const userColumns = `u.id::text,u.username,u.nickname,u.role_id::text,u.role_scope,u.tenant_id::text,u.org_id::text,
 u.must_change_password,u.status,u.version,u.created_at,u.updated_at`

func scanUser(row pgx.Row) (domain.ManagedUser, error) {
	var u domain.ManagedUser
	err := row.Scan(&u.ID, &u.Username, &u.Nickname, &u.RoleID, &u.Scope, &u.TenantID, &u.OrgID, &u.MustChangePassword, &u.Status, &u.Version, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, domain.ErrNotFound
	}
	return u, err
}

// loadSubtree 限制深度和节点数，遇到循环或超限不返回不完整范围。
func loadSubtree(ctx context.Context, tx pgx.Tx, tenantID, orgID string) ([]string, error) {
	rows, err := tx.Query(ctx, `WITH RECURSIVE tree AS (
 SELECT id,0 AS depth,ARRAY[id] AS path,false AS cycle FROM meta.orgs WHERE id=$1 AND tenant_id=$2
 UNION ALL SELECT o.id,t.depth+1,t.path||o.id,o.id=ANY(t.path) FROM meta.orgs o JOIN tree t ON o.parent_id=t.id
 WHERE o.tenant_id=$2 AND NOT t.cycle AND t.depth<32)
 SELECT id::text,depth,cycle FROM tree LIMIT 10001`, orgID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		var depth int
		var cycle bool
		if err = rows.Scan(&id, &depth, &cycle); err != nil {
			return nil, err
		}
		if cycle || depth >= 32 || len(ids) >= 10000 {
			return nil, domain.ErrUnavailable
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, domain.ErrInvalid
	}
	return ids, nil
}

// userScope 是所有账号列表/详情/写入共同使用的 SQL 范围，不在读完账号后才过滤。
const userScope = `($1::boolean OR (u.tenant_id=$2::uuid AND ($3::boolean OR u.org_id=ANY($4::uuid[]))))`

func (m *managementTx) scopeArgs() []any {
	return []any{m.actor.Scope == domain.ScopePlatform, m.actor.TenantID, m.actor.Scope == domain.ScopeTenant, m.orgIDs}
}
func (m *managementTx) user(ctx context.Context, id string) (domain.ManagedUser, error) {
	args := append(m.scopeArgs(), id)
	return scanUser(m.tx.QueryRow(ctx, "SELECT "+userColumns+" FROM auth.admin_users u WHERE "+userScope+" AND u.id=$5 AND u.deleted_at IS NULL", args...))
}
func (m *managementTx) listUsers(ctx context.Context, c domain.Command) (operationResult, error) {
	if c.TenantID != nil && m.actor.Scope != domain.ScopePlatform && !sameOptionalID(c.TenantID, m.actor.TenantID) {
		return operationResult{}, domain.ErrForbidden
	}
	if c.OrgID != nil {
		if err := m.checkOrg(ctx, c.TenantID, c.OrgID); err != nil {
			return operationResult{}, err
		}
	}
	where := ` FROM auth.admin_users u WHERE ` + userScope + ` AND u.deleted_at IS NULL AND ($5::uuid IS NULL OR u.tenant_id=$5) AND ($6::uuid IS NULL OR u.org_id=$6)`
	args := append(m.scopeArgs(), c.TenantID, c.OrgID)
	var total int
	if err := m.tx.QueryRow(ctx, "SELECT count(*)"+where, args...).Scan(&total); err != nil {
		return operationResult{}, err
	}
	args = append(args, c.PageSize, (c.Page-1)*c.PageSize)
	rows, err := m.tx.Query(ctx, "SELECT "+userColumns+where+" ORDER BY u.created_at,u.id LIMIT $7 OFFSET $8", args...)
	if err != nil {
		return operationResult{}, err
	}
	defer rows.Close()
	items := make([]domain.ManagedUser, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return operationResult{}, err
		}
		items = append(items, u)
	}
	return operationResult{value: domain.PageResult[domain.ManagedUser]{Items: items, Total: total, Page: c.Page, PageSize: c.PageSize}}, rows.Err()
}

func (m *managementTx) checkOrg(ctx context.Context, tenantID, orgID *string) error {
	if orgID == nil {
		if tenantID != nil {
			return domain.ErrInput
		}
		return nil
	}
	var actualTenant string
	if err := m.tx.QueryRow(ctx, "SELECT tenant_id::text FROM meta.orgs WHERE id=$1", *orgID).Scan(&actualTenant); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}
	if tenantID != nil && actualTenant != *tenantID {
		return domain.ErrInput
	}
	if m.actor.Scope == domain.ScopePlatform {
		return nil
	}
	if m.actor.TenantID == nil || actualTenant != *m.actor.TenantID {
		return domain.ErrForbidden
	}
	if m.actor.Scope == domain.ScopeTenant {
		return nil
	}
	for _, id := range m.orgIDs {
		if id == *orgID {
			return nil
		}
	}
	return domain.ErrForbidden
}

func (m *managementTx) createUser(ctx context.Context, c domain.Command) (operationResult, error) {
	input := c.NewUser
	role, ok := m.policy.Role(input.RoleID)
	if !ok {
		return operationResult{}, domain.ErrInput
	}
	if !m.canDelegate(role) {
		return operationResult{}, domain.ErrForbidden
	}
	if role.Scope == domain.ScopePlatform {
		if input.TenantID != nil || input.OrgID != nil {
			return operationResult{}, domain.ErrInput
		}
	} else {
		if input.TenantID == nil || input.OrgID == nil {
			return operationResult{}, domain.ErrInput
		}
		if err := m.checkOrg(ctx, input.TenantID, input.OrgID); err != nil {
			return operationResult{}, err
		}
	}
	id := uuid.NewString()
	if _, err := m.tx.Exec(ctx, `INSERT INTO auth.admin_users(id,username,password_hash,nickname,role_id,role_scope,tenant_id,org_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, input.Username, input.PasswordHash, input.Nickname, role.ID, role.Scope, input.TenantID, input.OrgID); err != nil {
		return operationResult{}, err
	}
	user, err := m.user(ctx, id)
	return operationResult{value: user, id: id, after: user}, err
}
func (m *managementTx) mutableUser(ctx context.Context, c domain.Command) (domain.ManagedUser, error) {
	user, err := m.user(ctx, c.ID)
	if err != nil {
		return user, err
	}
	if user.Version != c.Version {
		return user, domain.ErrConflict
	}
	role, ok := m.policy.Role(user.RoleID)
	if !ok {
		return user, domain.ErrUnavailable
	}
	if !m.canDelegate(role) {
		return user, domain.ErrForbidden
	}
	return user, nil
}
func (m *managementTx) updateUser(ctx context.Context, c domain.Command) (operationResult, error) {
	before, err := m.mutableUser(ctx, c)
	if err != nil {
		return operationResult{}, err
	}
	patch := c.UserChanges
	next := before
	if patch.Nickname != nil {
		next.Nickname = *patch.Nickname
	}
	if patch.Status != nil {
		next.Status = *patch.Status
	}
	if patch.MustChangePassword != nil {
		next.MustChangePassword = *patch.MustChangePassword
	}
	if patch.RoleID != nil {
		role, ok := m.policy.Role(*patch.RoleID)
		if !ok {
			return operationResult{}, domain.ErrInput
		}
		if !m.canDelegate(role) {
			return operationResult{}, domain.ErrForbidden
		}
		// 账号归属创建后固定，不能借角色切换把有部门的账号变成平台账号或反向迁移。
		if (role.Scope == domain.ScopePlatform) != (before.Scope == domain.ScopePlatform) {
			return operationResult{}, domain.ErrInput
		}
		next.RoleID, next.Scope = role.ID, role.Scope
	}
	invalidate := next.RoleID != before.RoleID || next.Status != before.Status || patch.MustChangePassword != nil
	if _, err = m.tx.Exec(ctx, `UPDATE auth.admin_users SET nickname=$2,role_id=$3,role_scope=$4,status=$5,must_change_password=$6,
 credential_version=credential_version+CASE WHEN $7::boolean THEN 1 ELSE 0 END,version=version+1,updated_at=now() WHERE id=$1`,
		c.ID, next.Nickname, next.RoleID, next.Scope, next.Status, next.MustChangePassword, invalidate); err != nil {
		return operationResult{}, err
	}
	after, err := m.user(ctx, c.ID)
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}
func (m *managementTx) deleteUser(ctx context.Context, c domain.Command) (operationResult, error) {
	before, err := m.mutableUser(ctx, c)
	if err != nil {
		return operationResult{}, err
	}
	if _, err = m.tx.Exec(ctx, `UPDATE auth.admin_users SET status='disabled',deleted_at=now(),credential_version=credential_version+1,
 version=version+1,updated_at=now() WHERE id=$1`, c.ID); err != nil {
		return operationResult{}, err
	}
	return operationResult{value: before, id: c.ID, before: before, after: map[string]any{"deleted": true}}, nil
}
