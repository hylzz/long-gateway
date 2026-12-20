package admin

// Authority 是当前请求的只读授权事实与领域规则；不读数据库，也不持有框架事务。
// 由应用层在事务内取得快照后创建，调用方不得修改传入的策略事实。
type Authority struct {
	actor  Account
	data   PolicyData
	policy Policy
	orgIDs []string
	build  PolicyBuilder
}

// NewAuthority 将事务快照构建为领域授权上下文。
func NewAuthority(actor Account, data PolicyData, orgIDs []string, build PolicyBuilder) (*Authority, error) {
	policy, err := build(data)
	if err != nil {
		return nil, err
	}
	return &Authority{actor: actor, data: data, policy: policy, orgIDs: orgIDs, build: build}, nil
}

// CheckAuthorizationIdentity 接受授权版本推进，但凭证、代际、角色或归属改变后拒绝旧身份继续操作。
func CheckAuthorizationIdentity(current Account, expected Identity) error {
	if !current.Active() || current.MustChangePassword || current.ID != expected.ID || current.RoleID != expected.RoleID || current.Scope != expected.Scope || current.CredentialVersion != expected.CredentialVersion || current.SessionEpoch != expected.SessionEpoch || !sameID(current.TenantID, expected.TenantID) || !sameID(current.OrgID, expected.OrgID) {
		return ErrInvalid
	}
	return nil
}

// Allows 同时检查精确 API 权限和全局资源的身份范围；菜单可见性不参与 API 授权。
func (m *Authority) Allows(op Operation) error {
	method, path := op.Route()
	allowed, err := m.policy.Allows(m.actor.RoleID, method, path)
	if err != nil {
		return err
	}
	if !allowed || m.actor.Scope == ScopeApp && op != CurrentMenus {
		return ErrForbidden
	}
	switch op {
	case CreateRole, UpdateRole, DeleteRole, SetPermissions, ListMenus, GetMenu, CreateMenu, UpdateMenu, DeleteMenu, SetRoleMenus:
		if m.actor.Scope != ScopePlatform {
			return ErrForbidden
		}
	}
	return nil
}

// UserScope 产生账号读取边界，供仓储在查询时限制客户与部门。
func (m *Authority) UserScope() UserScope {
	return UserScope{All: m.actor.Scope == ScopePlatform, TenantID: m.actor.TenantID, TenantWide: m.actor.Scope == ScopeTenant, OrgIDs: append([]string{}, m.orgIDs...)}
}

// CheckUserFilter 拒绝用列表过滤条件跨越客户边界。
func (m *Authority) CheckUserFilter(tenantID *string) error {
	if tenantID != nil && m.actor.Scope != ScopePlatform && !sameID(tenantID, m.actor.TenantID) {
		return ErrForbidden
	}
	return nil
}

// CheckOrg 校验已加载部门的客户归属及操作者范围，不执行存储读取。
func (m *Authority) CheckOrg(tenantID, orgID *string, actualTenant string) error {
	if orgID == nil {
		if tenantID != nil {
			return ErrInput
		}
		return nil
	}
	if tenantID != nil && actualTenant != *tenantID {
		return ErrInput
	}
	if m.actor.Scope == ScopePlatform {
		return nil
	}
	if m.actor.TenantID == nil || actualTenant != *m.actor.TenantID {
		return ErrForbidden
	}
	if m.actor.Scope == ScopeTenant {
		return nil
	}
	for _, id := range m.orgIDs {
		if id == *orgID {
			return nil
		}
	}
	return ErrForbidden
}

// CheckPlatformAdministrator 保证至少一个有效平台账号仍持有完整目录权限，包括继承权限。
func (m *Authority) CheckPlatformAdministrator(activeRoleIDs []string) error {
	for _, id := range activeRoleIDs {
		if len(m.data.Permissions) > 0 && len(m.policy.PermissionIDs(id)) == len(m.data.Permissions) {
			return nil
		}
	}
	return ErrConflict
}

// VisibleRole 只返回操作者可见角色，不透明越界统一为未找到。
func (m *Authority) VisibleRole(id string) (Role, error) {
	role, ok := m.policy.Role(id)
	if !ok {
		return role, ErrNotFound
	}
	if m.actor.Scope != ScopePlatform && !m.CanDelegate(role) {
		return Role{}, ErrNotFound
	}
	return role, nil
}

// MutableRole 检查角色修改范围、委派权限和乐观版本。
func (m *Authority) MutableRole(c Command) (Role, error) {
	if m.actor.Scope != ScopePlatform {
		return Role{}, ErrForbidden
	}
	r, err := m.VisibleRole(c.ID)
	if err != nil {
		return r, err
	}
	if !m.CanDelegate(r) {
		return r, ErrForbidden
	}
	if r.Version != c.Version {
		return r, ErrConflict
	}
	return r, nil
}

// ListRoles 按当前授权过滤后分页，不暴露不可委派角色。
func (m *Authority) ListRoles(c Command) (PageResult[Role], error) {
	items := make([]Role, 0)
	for _, r := range m.data.Roles {
		if m.actor.Scope == ScopePlatform || m.CanDelegate(r) {
			items = append(items, r)
		}
	}
	total := len(items)
	start, end := pageBounds(total, c.Page, c.PageSize)
	return PageResult[Role]{Items: items[start:end], Total: total, Page: c.Page, PageSize: c.PageSize}, nil
}

// ListAPIs 仅向非平台操作者展示其已有的 API 权限。
func (m *Authority) ListAPIs(c Command) (PageResult[Permission], error) {
	items := make([]Permission, 0)
	permitted := make(map[string]bool)
	for _, id := range m.policy.PermissionIDs(m.actor.RoleID) {
		permitted[id] = true
	}
	for _, p := range m.data.Permissions {
		if m.actor.Scope == ScopePlatform || permitted[p.ID] {
			items = append(items, p)
		}
	}
	total := len(items)
	start, end := pageBounds(total, c.Page, c.PageSize)
	return PageResult[Permission]{Items: items[start:end], Total: total, Page: c.Page, PageSize: c.PageSize}, nil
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

// CheckRoleChange 构建候选全图，拒绝循环/跨 scope 继承和借由父节点取得超出操作者的权限。
func (m *Authority) CheckRoleChange(next Role) error {
	candidate := m.data
	candidate.Roles = append([]Role{}, m.data.Roles...)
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
		return ErrInput
	}
	if !subset(policy.PermissionIDs(next.ID), m.policy.PermissionIDs(m.actor.RoleID)) {
		return ErrForbidden
	}
	return nil
}

// GrantsView 返回指定角色的直接授权与有效继承授权。
func (m *Authority) GrantsView(r Role) GrantsView {
	direct := make([]string, 0)
	for _, g := range m.data.Grants {
		if g.RoleID == r.ID {
			direct = append(direct, g.PermissionID)
		}
	}
	return GrantsView{RoleID: r.ID, Version: r.Version, DirectIDs: direct, EffectiveIDs: m.policy.PermissionIDs(r.ID)}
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

// CanDelegate 判断目标角色是否在当前身份可委派的范围和权限子集内。
func (m *Authority) CanDelegate(role Role) bool {
	if !subset(m.policy.PermissionIDs(role.ID), m.policy.PermissionIDs(m.actor.RoleID)) {
		return false
	}
	switch m.actor.Scope {
	case ScopePlatform:
		return true
	case ScopeTenant:
		return role.Delegatable && role.Scope != ScopePlatform
	case ScopeOrg:
		return role.Delegatable && (role.Scope == ScopeOrg || role.Scope == ScopeApp)
	default:
		return false
	}
}

// CurrentRole 返回当前操作者角色，不应用向其他角色委派的可见性条件。
func (m *Authority) CurrentRole() (Role, error) {
	role, ok := m.policy.Role(m.actor.RoleID)
	if !ok {
		return Role{}, ErrUnavailable
	}
	return role, nil
}
