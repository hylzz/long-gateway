package postgres

import (
	"context"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

func (m *managementTx) visibleRole(id string) (domain.Role, error) {
	role, ok := m.policy.Role(id)
	if !ok {
		return role, domain.ErrNotFound
	}
	if m.actor.Scope != domain.ScopePlatform && !m.canDelegate(role) {
		return domain.Role{}, domain.ErrNotFound
	}
	return role, nil
}
func (m *managementTx) mutableRole(c domain.Command) (domain.Role, error) {
	if m.actor.Scope != domain.ScopePlatform {
		return domain.Role{}, domain.ErrForbidden
	}
	r, err := m.visibleRole(c.ID)
	if err != nil {
		return r, err
	}
	if !m.canDelegate(r) {
		return r, domain.ErrForbidden
	}
	if r.Version != c.Version {
		return r, domain.ErrConflict
	}
	return r, nil
}

func (m *managementTx) listRoles(c domain.Command) (operationResult, error) {
	items := make([]domain.Role, 0)
	for _, r := range m.data.Roles {
		if m.actor.Scope == domain.ScopePlatform || m.canDelegate(r) {
			items = append(items, r)
		}
	}
	total := len(items)
	start, end := pageBounds(total, c.Page, c.PageSize)
	return operationResult{value: domain.PageResult[domain.Role]{Items: items[start:end], Total: total, Page: c.Page, PageSize: c.PageSize}}, nil
}
func (m *managementTx) listAPIs(c domain.Command) (operationResult, error) {
	items := make([]domain.Permission, 0)
	permitted := make(map[string]bool)
	for _, id := range m.policy.PermissionIDs(m.actor.RoleID) {
		permitted[id] = true
	}
	for _, p := range m.data.Permissions {
		if m.actor.Scope == domain.ScopePlatform || permitted[p.ID] {
			items = append(items, p)
		}
	}
	total := len(items)
	start, end := pageBounds(total, c.Page, c.PageSize)
	return operationResult{value: domain.PageResult[domain.Permission]{Items: items[start:end], Total: total, Page: c.Page, PageSize: c.PageSize}}, nil
}
func pageBounds(total, page, size int) (int, int) {
	start := (page - 1) * size
	if start > total {
		start = total
	}
	end := start + size
	if end > total {
		end = total
	}
	return start, end
}

// checkRoleChange 构建候选全图，拒绝循环/跨 scope 继承和借由父节点取得超出操作者的权限。
func (m *managementTx) checkRoleChange(next domain.Role) error {
	candidate := m.data
	candidate.Roles = append([]domain.Role{}, m.data.Roles...)
	found := false
	for i, r := range candidate.Roles {
		if r.ID == next.ID {
			candidate.Roles[i] = next
			found = true
		}
	}
	if !found {
		candidate.Roles = append(candidate.Roles, next)
	}
	policy, err := m.build(candidate)
	if err != nil {
		return domain.ErrInput
	}
	if !subset(policy.PermissionIDs(next.ID), m.policy.PermissionIDs(m.actor.RoleID)) {
		return domain.ErrForbidden
	}
	return nil
}

func (m *managementTx) createRole(ctx context.Context, c domain.Command) (operationResult, error) {
	if m.actor.Scope != domain.ScopePlatform {
		return operationResult{}, domain.ErrForbidden
	}
	if len(m.data.Roles) >= 1024 {
		return operationResult{}, domain.ErrConflict
	}
	input := c.NewRole
	next := domain.Role{ID: uuid.NewString(), Code: input.Code, Name: input.Name, Scope: input.Scope, ParentID: input.ParentID, Delegatable: input.Delegatable, Version: 1}
	if err := m.checkRoleChange(next); err != nil {
		return operationResult{}, err
	}
	role, err := scanRole(m.tx.QueryRow(ctx, `INSERT INTO auth.roles (id,code,name,scope,parent_id,delegatable,default_router)
 VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,'')) RETURNING `+roleColumns, next.ID, next.Code, next.Name, next.Scope, next.ParentID, next.Delegatable, input.DefaultRouter))
	return operationResult{value: role, id: role.ID, after: role}, err
}
func (m *managementTx) updateRole(ctx context.Context, c domain.Command) (operationResult, error) {
	before, err := m.mutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	patch := c.RoleChanges
	if before.Builtin && (patch.ParentSet || patch.Delegatable != nil) {
		return operationResult{}, domain.ErrConflict
	}
	next := before
	if patch.Name != nil {
		next.Name = *patch.Name
	}
	if patch.ParentSet {
		next.ParentID = patch.ParentID
	}
	if patch.Delegatable != nil {
		next.Delegatable = *patch.Delegatable
	}
	if patch.DefaultRouter != nil {
		if *patch.DefaultRouter == "" {
			next.DefaultRouter = nil
		} else {
			next.DefaultRouter = patch.DefaultRouter
		}
	}
	if next.Scope == domain.ScopePlatform && next.Delegatable {
		return operationResult{}, domain.ErrInput
	}
	if err = m.checkRoleChange(next); err != nil {
		return operationResult{}, err
	}
	after, err := scanRole(m.tx.QueryRow(ctx, `UPDATE auth.roles SET name=$2,parent_id=$3,delegatable=$4,default_router=$5,version=version+1,updated_at=now()
 WHERE id=$1 RETURNING `+roleColumns, c.ID, next.Name, next.ParentID, next.Delegatable, next.DefaultRouter))
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}
func (m *managementTx) deleteRole(ctx context.Context, c domain.Command) (operationResult, error) {
	before, err := m.mutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	if before.Builtin {
		return operationResult{}, domain.ErrConflict
	}
	if _, err = m.tx.Exec(ctx, "DELETE FROM auth.roles WHERE id=$1", c.ID); err != nil {
		return operationResult{}, err
	}
	return operationResult{id: c.ID, before: before}, nil
}
func (m *managementTx) getPermissions(c domain.Command) (operationResult, error) {
	role, err := m.visibleRole(c.ID)
	if err != nil {
		return operationResult{}, err
	}
	view := m.grantsView(role)
	return operationResult{value: view}, nil
}
func (m *managementTx) grantsView(r domain.Role) domain.GrantsView {
	direct := make([]string, 0)
	for _, g := range m.data.Grants {
		if g.RoleID == r.ID {
			direct = append(direct, g.PermissionID)
		}
	}
	return domain.GrantsView{RoleID: r.ID, Version: r.Version, DirectIDs: direct, EffectiveIDs: m.policy.PermissionIDs(r.ID)}
}
func (m *managementTx) setPermissions(ctx context.Context, c domain.Command) (operationResult, error) {
	role, err := m.mutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	if role.Builtin {
		return operationResult{}, domain.ErrConflict
	}
	known := map[string]bool{}
	for _, p := range m.data.Permissions {
		known[p.ID] = true
	}
	for _, id := range c.PermissionIDs {
		if !known[id] {
			return operationResult{}, domain.ErrInput
		}
	}
	if !subset(c.PermissionIDs, m.policy.PermissionIDs(m.actor.RoleID)) {
		return operationResult{}, domain.ErrForbidden
	}
	before := m.grantsView(role)
	if len(m.data.Grants)-len(before.DirectIDs)+len(c.PermissionIDs) > 16384 {
		return operationResult{}, domain.ErrConflict
	}
	if _, err = m.tx.Exec(ctx, "DELETE FROM auth.role_permissions WHERE role_id=$1", c.ID); err != nil {
		return operationResult{}, err
	}
	if _, err = m.tx.Exec(ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1,unnest($2::uuid[])`, c.ID, c.PermissionIDs); err != nil {
		return operationResult{}, err
	}
	if _, err = m.tx.Exec(ctx, "UPDATE auth.roles SET version=version+1,updated_at=now() WHERE id=$1", c.ID); err != nil {
		return operationResult{}, err
	}
	data, err := loadPolicy(ctx, m.tx)
	if err != nil {
		return operationResult{}, err
	}
	policy, err := m.build(data)
	if err != nil {
		return operationResult{}, err
	}
	m.data, m.policy = data, policy
	role.Version++
	after := m.grantsView(role)
	return operationResult{value: after, id: c.ID, before: before, after: after}, nil
}
