package admin

import "sort"

// RoleMenus 合并角色与同 scope 父角色的菜单权限；使用传入的权限数据，不读数据库，也不按菜单隐藏状态过滤授权。
func (m *Authority) RoleMenus(role Role, grants []MenuGrant) (RoleMenusView, error) {
	view := RoleMenusView{RoleID: role.ID, Version: role.Version, DirectIDs: make([]string, 0), EffectiveIDs: make([]string, 0)}
	ancestors := map[string]bool{role.ID: true}
	for role.ParentID != nil {
		parent, ok := m.policy.Role(*role.ParentID)
		if !ok || parent.Scope != role.Scope || ancestors[parent.ID] {
			return view, ErrUnavailable
		}
		ancestors[parent.ID] = true
		role = parent
	}
	if len(grants) > 16384 {
		return view, ErrUnavailable
	}
	effective := map[string]bool{}
	for _, grant := range grants {
		if grant.RoleID == view.RoleID {
			view.DirectIDs = append(view.DirectIDs, grant.MenuID)
		}
		if ancestors[grant.RoleID] {
			effective[grant.MenuID] = true
		}
	}
	sort.Strings(view.DirectIDs)
	for id := range effective {
		view.EffectiveIDs = append(view.EffectiveIDs, id)
	}
	sort.Strings(view.EffectiveIDs)
	return view, nil
}

// CheckMenuGrants 验证直接菜单授权引用和总量；导航授权不改变 API 权限。
func CheckMenuGrants(menus []Menu, grants []MenuGrant, before RoleMenusView, ids []string) error {
	known := map[string]bool{}
	for _, menu := range menus {
		known[menu.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return ErrInput
		}
	}
	if len(grants)-len(before.DirectIDs)+len(ids) > 16384 {
		return ErrConflict
	}
	return nil
}
