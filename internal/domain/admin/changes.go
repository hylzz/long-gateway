package admin

// NewManagedUser 检查新账号的角色委派及固定归属；部门存在性由调用方读取后另行检查。
func (m *Authority) NewManagedUser(input NewUser) (Role, error) {
	role, ok := m.policy.Role(input.RoleID)
	if !ok {
		return role, ErrInput
	}
	if !m.CanDelegate(role) {
		return role, ErrForbidden
	}
	if role.Scope == ScopePlatform {
		if input.TenantID != nil || input.OrgID != nil {
			return role, ErrInput
		}
	} else if input.TenantID == nil || input.OrgID == nil {
		return role, ErrInput
	}
	return role, nil
}

// MutableUser 检查当前账号版本及操作者对其角色的委派权限。
func (m *Authority) MutableUser(user ManagedUser, version int64) error {
	if user.Version != version {
		return ErrConflict
	}
	role, ok := m.policy.Role(user.RoleID)
	if !ok {
		return ErrUnavailable
	}
	if !m.CanDelegate(role) {
		return ErrForbidden
	}
	return nil
}

// ChangeUser 生成账号候选状态与凭证失效标记，不修改原对象；归属不能随角色切换迁移。
func (m *Authority) ChangeUser(before ManagedUser, patch UserChanges) (ManagedUser, bool, error) {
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
			return next, false, ErrInput
		}
		if !m.CanDelegate(role) {
			return next, false, ErrForbidden
		}
		if (role.Scope == ScopePlatform) != (before.Scope == ScopePlatform) {
			return next, false, ErrInput
		}
		next.RoleID, next.Scope = role.ID, role.Scope
	}
	invalidate := next.RoleID != before.RoleID || next.Status != before.Status || patch.MustChangePassword != nil
	return next, invalidate, nil
}

// NewRole 检查角色总量、同范围继承以及新角色不能超过操作者权限。
func (m *Authority) NewRole(id string, input NewRole) (Role, error) {
	if m.actor.Scope != ScopePlatform {
		return Role{}, ErrForbidden
	}
	if len(m.data.Roles) >= 1024 {
		return Role{}, ErrConflict
	}
	next := Role{ID: id, Code: input.Code, Name: input.Name, Scope: input.Scope, ParentID: input.ParentID, Delegatable: input.Delegatable, Version: 1}
	if input.DefaultRouter != "" {
		route := input.DefaultRouter
		next.DefaultRouter = &route
	}
	return next, m.CheckRoleChange(next)
}

// ChangeRole 应用可修改属性并检查内置角色保护；输入和原对象均保持不变。
func (m *Authority) ChangeRole(before Role, patch RoleChanges) (Role, error) {
	if before.Builtin && (patch.ParentSet || patch.Delegatable != nil) {
		return Role{}, ErrConflict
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
		next.DefaultRouter = nil
		if *patch.DefaultRouter != "" {
			next.DefaultRouter = patch.DefaultRouter
		}
	}
	if next.Scope == ScopePlatform && next.Delegatable {
		return Role{}, ErrInput
	}
	return next, m.CheckRoleChange(next)
}

// CheckDeleteRole 禁止删除内置角色；持久化引用约束仍由仓储原子执行。
func CheckDeleteRole(role Role) error {
	if role.Builtin {
		return ErrConflict
	}
	return nil
}

// CheckPermissions 验证整组授权替换；内置角色 API 权限仅允许迁移维护。
func (m *Authority) CheckPermissions(role Role, ids []string) error {
	if role.Builtin {
		return ErrConflict
	}
	known := map[string]bool{}
	for _, p := range m.data.Permissions {
		known[p.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return ErrInput
		}
	}
	if !subset(ids, m.policy.PermissionIDs(m.actor.RoleID)) {
		return ErrForbidden
	}
	if len(m.data.Grants)-len(m.GrantsView(role).DirectIDs)+len(ids) > 16384 {
		return ErrConflict
	}
	return nil
}

// NewMenuCandidate 创建经过父子图校验的候选菜单，不修改已有树。
func NewMenuCandidate(id string, input NewMenu, menus []Menu) (Menu, error) {
	if len(menus) >= MaxMenus {
		return Menu{}, ErrConflict
	}
	next := Menu{ID: id, Code: input.Code, ParentID: input.ParentID, Title: input.Title, Route: input.Route, SortOrder: input.SortOrder, Hidden: input.Hidden}
	candidate := append(append([]Menu{}, menus...), next)
	return next, ValidateMenus(candidate)
}

// MenuByID 从完整树取得菜单；不存在返回统一资源错误。
func MenuByID(menus []Menu, id string) (Menu, error) {
	for _, menu := range menus {
		if menu.ID == id {
			return menu, nil
		}
	}
	return Menu{}, ErrNotFound
}

// ChangeMenu 应用局部修改并验证候选整图，避免重设父节点形成循环。
func ChangeMenu(before Menu, patch MenuChanges, menus []Menu) (Menu, error) {
	next := before
	if patch.ParentSet {
		next.ParentID = patch.ParentID
	}
	if patch.RouteSet {
		next.Route = patch.Route
	}
	if patch.Title != nil {
		next.Title = *patch.Title
	}
	if patch.SortOrder != nil {
		next.SortOrder = *patch.SortOrder
	}
	if patch.Hidden != nil {
		next.Hidden = *patch.Hidden
	}
	candidate := append([]Menu{}, menus...)
	for i, menu := range candidate {
		if menu.ID == next.ID {
			candidate[i] = next
		}
	}
	return next, ValidateMenus(candidate)
}

// CheckDeleteMenu 只允许删除叶节点，不级联删除子树。
func CheckDeleteMenu(id string, menus []Menu) error {
	for _, menu := range menus {
		if menu.ParentID != nil && *menu.ParentID == id {
			return ErrConflict
		}
	}
	return nil
}

// CheckVersion 为领域修改提供统一的乐观版本判断。
func CheckVersion(actual, expected int64) error {
	if actual != expected {
		return ErrConflict
	}
	return nil
}
