package admin

// Authority 根据本次事务读取的账号、角色和权限，判断 API 操作、角色委派及数据范围是否允许。
// 本对象不读数据库；创建后，调用方不得修改传入的角色和权限数据。
type Authority struct {
	actor  Account
	data   PolicyData
	policy Policy
	orgIDs []string
	build  PolicyBuilder
}

// NewAuthority 根据当前账号、角色权限和部门标识列表创建权限检查对象。
func NewAuthority(actor Account, data PolicyData, orgIDs []string, build PolicyBuilder) (*Authority, error) {
	policy, err := build(data)
	if err != nil {
		return nil, err
	}
	return &Authority{actor: actor, data: data, policy: policy, orgIDs: orgIDs, build: build}, nil
}

// CheckAuthorizationIdentity 在事务内复查当前账号是否仍有效，并与认证时的身份比较。
// 允许 API 授权版本变化，因为随后会读取最新权限；凭证版本、会话失效版本、角色或归属变化则拒绝操作。
func CheckAuthorizationIdentity(current Account, expected Identity) error {
	if !current.Active() || current.MustChangePassword || current.ID != expected.ID || current.RoleID != expected.RoleID || current.Scope != expected.Scope || current.CredentialVersion != expected.CredentialVersion || current.SessionEpoch != expected.SessionEpoch || !sameID(current.TenantID, expected.TenantID) || !sameID(current.OrgID, expected.OrgID) {
		return ErrInvalid
	}
	return nil
}

// Allows 先检查精确 API 权限，再检查操作允许的身份范围；菜单可见性不参与 API 授权。
func (m *Authority) Allows(op Operation) error {
	method, path := op.Route()
	allowed, err := m.policy.Allows(m.actor.RoleID, method, path)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return m.checkOperationScope(op)
}

// checkOperationScope 明确各类操作允许的身份范围，不替代目标资源的数据范围或负责人绑定检查。
// 新增操作必须显式声明范围；未知操作或身份范围默认拒绝。
func (m *Authority) checkOperationScope(op Operation) error {
	scope := m.actor.Scope
	var allowed bool
	switch op {
	case CreateRole, UpdateRole, DeleteRole, SetPermissions, ListMenus, GetMenu, CreateMenu, UpdateMenu, DeleteMenu, SetRoleMenus:
		// 全局角色维护、授权变更及完整菜单维护只向平台身份开放。
		allowed = scope == ScopePlatform
	case ListUsers, GetUser, CreateUser, UpdateUser, DeleteUser, ListRoles, GetRole, GetPermissions, GetRoleMenus, ListAPIs:
		// 账号管理和授权查询面向平台、客户及部门管理者；具体操作仍须检查目标资源是否在允许的数据范围内。
		allowed = scope == ScopePlatform || scope == ScopeTenant || scope == ScopeOrg
	case CurrentMenus:
		// 本人导航查询也向 App 负责人开放，但仍须通过 API 权限检查。
		allowed = scope == ScopePlatform || scope == ScopeTenant || scope == ScopeOrg || scope == ScopeApp
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

// UserScope 返回当前账号允许访问的客户和部门范围，供数据库查询直接添加过滤条件。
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

// VisibleRole 查询当前账号可见的角色；角色不存在或超出可委派范围时均返回 ErrNotFound。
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

// CheckRoleChange 将新角色放入完整角色集合后检查继承关系，拒绝循环、跨 scope 继承，以及通过父角色取得超出操作者的权限。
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

// CanDelegate 判断当前账号能否把目标角色分配给其他账号，检查身份范围、角色是否可委派，以及目标权限是否超出自身权限。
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

// CurrentRole 返回当前账号自己的角色；查询本人导航不要求有向其他账号分配该角色的权限。
func (m *Authority) CurrentRole() (Role, error) {
	role, ok := m.policy.Role(m.actor.RoleID)
	if !ok {
		return Role{}, ErrUnavailable
	}
	return role, nil
}
