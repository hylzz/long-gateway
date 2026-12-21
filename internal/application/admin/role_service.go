package admin

import (
	"context"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// RoleService 处理角色查询和维护，以及角色的 API 权限和菜单授权。
type RoleService struct {
	authorization *AuthorizationExecutor
}

// NewRoleService 创建角色服务；authorization 为 nil 时，角色查询和修改均返回不可用错误。
func NewRoleService(authorization *AuthorizationExecutor) *RoleService {
	return &RoleService{authorization: authorization}
}

// ListRoles 分页查询可见角色。
func (s *RoleService) ListRoles(ctx context.Context, actor domain.Identity, query domain.PageQuery) (domain.PageResult[domain.Role], error) {
	return authorizedResult[domain.PageResult[domain.Role]](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.ListRoles, Page: query.Page, PageSize: query.PageSize}, s.listRoles))
}

// GetRole 查询可见角色。
func (s *RoleService) GetRole(ctx context.Context, actor domain.Identity, id string) (domain.Role, error) {
	return authorizedResult[domain.Role](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.GetRole, ID: id}, s.getRole))
}

// CreateRole 创建具有合法继承关系的角色。
func (s *RoleService) CreateRole(ctx context.Context, actor domain.Identity, input domain.NewRole, requestID string) (domain.Role, error) {
	return authorizedResult[domain.Role](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.CreateRole, NewRole: &input, RequestID: requestID}, s.createRole))
}

// UpdateRole 修改角色并检查继承及内置属性约束。
func (s *RoleService) UpdateRole(ctx context.Context, actor domain.Identity, id string, version int64, patch domain.RoleChanges, requestID string) (domain.Role, error) {
	return authorizedResult[domain.Role](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.UpdateRole, ID: id, Version: version, RoleChanges: &patch, RequestID: requestID}, s.updateRole))
}

// DeleteRole 删除未被引用的非内置角色。
func (s *RoleService) DeleteRole(ctx context.Context, actor domain.Identity, id string, version int64, requestID string) error {
	_, err := s.authorization.execute(ctx, actor, domain.Command{Operation: domain.DeleteRole, ID: id, Version: version, RequestID: requestID}, s.deleteRole)
	return err
}

// GetPermissions 查询直接及继承 API 权限。
func (s *RoleService) GetPermissions(ctx context.Context, actor domain.Identity, id string) (domain.GrantsView, error) {
	return authorizedResult[domain.GrantsView](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.GetPermissions, ID: id}, s.getPermissions))
}

// SetPermissions 整组替换角色直接 API 权限。
func (s *RoleService) SetPermissions(ctx context.Context, actor domain.Identity, id string, version int64, ids []string, requestID string) (domain.GrantsView, error) {
	return authorizedResult[domain.GrantsView](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.SetPermissions, ID: id, Version: version, PermissionIDs: ids, RequestID: requestID}, s.setPermissions))
}

// GetRoleMenus 查询角色的直接与继承菜单。
func (s *RoleService) GetRoleMenus(ctx context.Context, actor domain.Identity, id string) (domain.RoleMenusView, error) {
	return authorizedResult[domain.RoleMenusView](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.GetRoleMenus, ID: id}, s.getRoleMenus))
}

// SetRoleMenus 整组替换角色直接菜单授权。
func (s *RoleService) SetRoleMenus(ctx context.Context, actor domain.Identity, id string, version int64, ids []string, requestID string) (domain.RoleMenusView, error) {
	return authorizedResult[domain.RoleMenusView](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.SetRoleMenus, ID: id, Version: version, MenuIDs: ids, RequestID: requestID}, s.setRoleMenus))
}

func (s *RoleService) createRole(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	next, err := tx.authority.NewRole(uuid.NewString(), *c.NewRole)
	if err != nil {
		return operationResult{}, err
	}
	after, err := tx.store.InsertRole(ctx, next)
	return operationResult{value: after, id: after.ID, after: after}, err
}

func (s *RoleService) updateRole(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	before, err := tx.authority.MutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	next, err := tx.authority.ChangeRole(before, *c.RoleChanges)
	if err != nil {
		return operationResult{}, err
	}
	after, err := tx.store.UpdateRole(ctx, next)
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}

func (s *RoleService) deleteRole(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	before, err := tx.authority.MutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	if err = domain.CheckDeleteRole(before); err != nil {
		return operationResult{}, err
	}
	if err = tx.store.DeleteRole(ctx, c.ID, c.Version); err != nil {
		return operationResult{}, err
	}
	return operationResult{id: c.ID, before: before}, nil
}

func (s *RoleService) setPermissions(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	role, err := tx.authority.MutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	if err = tx.authority.CheckPermissions(role, c.PermissionIDs); err != nil {
		return operationResult{}, err
	}
	before := tx.authority.GrantsView(role)
	if err = tx.store.ReplacePermissions(ctx, c.ID, c.Version, c.PermissionIDs); err != nil {
		return operationResult{}, err
	}
	current, err := tx.reloadAuthority(ctx)
	if err != nil {
		return operationResult{}, err
	}
	updated, err := current.VisibleRole(c.ID)
	if err != nil {
		return operationResult{}, err
	}
	after := current.GrantsView(updated)
	return operationResult{value: after, id: c.ID, before: before, after: after}, nil
}

func (s *RoleService) listRoles(_ context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	value, err := tx.authority.ListRoles(c)
	return operationResult{value: value}, err
}

func (s *RoleService) getRole(_ context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	value, err := tx.authority.VisibleRole(c.ID)
	return operationResult{value: value}, err
}

func (s *RoleService) getPermissions(_ context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	role, err := tx.authority.VisibleRole(c.ID)
	if err != nil {
		return operationResult{}, err
	}
	return operationResult{value: tx.authority.GrantsView(role)}, nil
}

func (s *RoleService) getRoleMenus(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	// 菜单存在循环、缺失父节点或超限时，拒绝读取授权，避免返回不完整的菜单权限。
	if _, err := tx.loadMenus(ctx); err != nil {
		return operationResult{}, err
	}
	role, err := tx.authority.VisibleRole(c.ID)
	if err != nil {
		return operationResult{}, err
	}
	grants, err := tx.store.MenuGrants(ctx)
	if err != nil {
		return operationResult{}, err
	}
	view, err := tx.authority.RoleMenus(role, grants)
	return operationResult{value: view}, err
}

func (s *RoleService) setRoleMenus(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	role, err := tx.authority.MutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	menus, err := tx.loadMenus(ctx)
	if err != nil {
		return operationResult{}, err
	}
	grants, err := tx.store.MenuGrants(ctx)
	if err != nil {
		return operationResult{}, err
	}
	before, err := tx.authority.RoleMenus(role, grants)
	if err != nil {
		return operationResult{}, err
	}
	if err = domain.CheckMenuGrants(menus, grants, before, c.MenuIDs); err != nil {
		return operationResult{}, err
	}
	if err = tx.store.ReplaceMenus(ctx, c.ID, c.Version, c.MenuIDs); err != nil {
		return operationResult{}, err
	}
	grants, err = tx.store.MenuGrants(ctx)
	if err != nil {
		return operationResult{}, err
	}
	role.Version++
	after, err := tx.authority.RoleMenus(role, grants)
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}
