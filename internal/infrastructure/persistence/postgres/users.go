package postgres

import (
	"context"
	"errors"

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
 WHERE o.tenant_id=$2 AND NOT t.cycle AND t.depth<$3)
 SELECT id::text,depth,cycle FROM tree LIMIT $4`, orgID, tenantID, domain.MaxOrgDepth, domain.MaxOrgSubtree+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	nodes := make([]domain.OrgTraversal, 0)
	for rows.Next() {
		var node domain.OrgTraversal
		if err = rows.Scan(&node.ID, &node.Depth, &node.Cycle); err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return domain.OrgSubtreeIDs(nodes)
}

// userScope 是账号查询的客户和部门过滤条件；平台可跨客户，客户管理员限本客户，部门管理员限允许的部门集合。
const userScope = `($1::boolean OR (u.tenant_id=$2::uuid AND ($3::boolean OR u.org_id=ANY($4::uuid[]))))`

func scopeArgs(scope domain.UserScope) []any {
	return []any{scope.All, scope.TenantID, scope.TenantWide, scope.OrgIDs}
}
func (s *authorizationStore) User(ctx context.Context, scope domain.UserScope, id string) (domain.ManagedUser, error) {
	args := append(scopeArgs(scope), id)
	return scanUser(s.tx.QueryRow(ctx, "SELECT "+userColumns+" FROM auth.admin_users u WHERE "+userScope+" AND u.id=$5 AND u.deleted_at IS NULL", args...))
}
func (s *authorizationStore) Users(ctx context.Context, scope domain.UserScope, c domain.UserQuery) (domain.PageResult[domain.ManagedUser], error) {
	where := ` FROM auth.admin_users u WHERE ` + userScope + ` AND u.deleted_at IS NULL AND ($5::uuid IS NULL OR u.tenant_id=$5) AND ($6::uuid IS NULL OR u.org_id=$6)`
	args := append(scopeArgs(scope), c.TenantID, c.OrgID)
	var total int
	if err := s.tx.QueryRow(ctx, "SELECT count(*)"+where, args...).Scan(&total); err != nil {
		return domain.PageResult[domain.ManagedUser]{}, err
	}
	args = append(args, c.PageSize, (c.Page-1)*c.PageSize)
	rows, err := s.tx.Query(ctx, "SELECT "+userColumns+where+" ORDER BY u.created_at,u.id LIMIT $7 OFFSET $8", args...)
	if err != nil {
		return domain.PageResult[domain.ManagedUser]{}, err
	}
	defer rows.Close()
	items := make([]domain.ManagedUser, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return domain.PageResult[domain.ManagedUser]{}, err
		}
		items = append(items, u)
	}
	return domain.PageResult[domain.ManagedUser]{Items: items, Total: total, Page: c.Page, PageSize: c.PageSize}, rows.Err()
}

func (s *authorizationStore) InsertUser(ctx context.Context, id string, input domain.NewUser, roleScope string) error {
	_, err := s.tx.Exec(ctx, `INSERT INTO auth.admin_users(id,username,password_hash,nickname,role_id,role_scope,tenant_id,org_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, input.Username, input.PasswordHash, input.Nickname, input.RoleID, roleScope, input.TenantID, input.OrgID)
	return err
}
func (s *authorizationStore) UpdateUser(ctx context.Context, next domain.ManagedUser, invalidate bool) error {
	return changed(s.tx.Exec(ctx, `UPDATE auth.admin_users SET nickname=$2,role_id=$3,role_scope=$4,status=$5,must_change_password=$6,
 credential_version=credential_version+CASE WHEN $7::boolean THEN 1 ELSE 0 END,version=version+1,updated_at=now() WHERE id=$1 AND version=$8 AND deleted_at IS NULL`, next.ID, next.Nickname, next.RoleID, next.Scope, next.Status, next.MustChangePassword, invalidate, next.Version))
}
func (s *authorizationStore) DeleteUser(ctx context.Context, id string, version int64) error {
	return changed(s.tx.Exec(ctx, `UPDATE auth.admin_users SET status='disabled',deleted_at=now(),credential_version=credential_version+1,
 version=version+1,updated_at=now() WHERE id=$1 AND version=$2 AND deleted_at IS NULL`, id, version))
}
