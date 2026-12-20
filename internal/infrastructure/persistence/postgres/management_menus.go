package postgres

import (
	"context"
	"errors"
	"sort"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/jackc/pgx/v5"
)

const menuColumns = `id::text,code,parent_id::text,title,route,sort_order,hidden,version,created_at,updated_at`

func scanMenu(row pgx.Row) (domain.Menu, error) {
	var menu domain.Menu
	err := row.Scan(&menu.ID, &menu.Code, &menu.ParentID, &menu.Title, &menu.Route, &menu.SortOrder, &menu.Hidden, &menu.Version, &menu.CreatedAt, &menu.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return menu, domain.ErrNotFound
	}
	return menu, err
}

func (m *managementTx) loadMenus(ctx context.Context) ([]domain.Menu, error) {
	rows, err := m.tx.Query(ctx, "SELECT "+menuColumns+" FROM auth.menus ORDER BY id LIMIT 257")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	menus := make([]domain.Menu, 0)
	for rows.Next() {
		menu, err := scanMenu(rows)
		if err != nil {
			return nil, err
		}
		menus = append(menus, menu)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if domain.ValidateMenus(menus) != nil {
		return nil, domain.ErrUnavailable
	}
	return menus, nil
}

// menuOperation 只允许平台维护全局定义；当前导航仍可供有读取权限的 App 账号使用。
func (m *managementTx) menuOperation(ctx context.Context, c domain.Command) (operationResult, error) {
	switch c.Operation {
	case domain.CurrentMenus, domain.GetRoleMenus:
	default:
		if m.actor.Scope != domain.ScopePlatform {
			return operationResult{}, domain.ErrForbidden
		}
	}
	menus, err := m.loadMenus(ctx)
	if err != nil {
		return operationResult{}, err
	}
	switch c.Operation {
	case domain.ListMenus:
		tree, err := domain.BuildMenuTree(menus, nil, false)
		return operationResult{value: tree}, err
	case domain.CurrentMenus:
		role, ok := m.policy.Role(m.actor.RoleID)
		if !ok {
			return operationResult{}, domain.ErrUnavailable
		}
		view, _, err := m.roleMenus(ctx, role)
		if err != nil {
			return operationResult{}, err
		}
		tree, err := domain.BuildMenuTree(menus, view.EffectiveIDs, true)
		if err != nil {
			return operationResult{}, domain.ErrUnavailable
		}
		return operationResult{value: tree}, nil
	case domain.GetRoleMenus:
		role, err := m.visibleRole(c.ID)
		if err != nil {
			return operationResult{}, err
		}
		view, _, err := m.roleMenus(ctx, role)
		return operationResult{value: view}, err
	case domain.SetRoleMenus:
		return m.setRoleMenus(ctx, c, menus)
	case domain.CreateMenu:
		if len(menus) >= domain.MaxMenus {
			return operationResult{}, domain.ErrConflict
		}
		input := c.NewMenu
		next := domain.Menu{ID: uuid.NewString(), Code: input.Code, ParentID: input.ParentID, Title: input.Title, Route: input.Route, SortOrder: input.SortOrder, Hidden: input.Hidden}
		if domain.ValidateMenus(append(menus, next)) != nil {
			return operationResult{}, domain.ErrInput
		}
		after, err := scanMenu(m.tx.QueryRow(ctx, `INSERT INTO auth.menus(id,code,parent_id,title,route,sort_order,hidden) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+menuColumns, next.ID, next.Code, next.ParentID, next.Title, next.Route, next.SortOrder, next.Hidden))
		return operationResult{value: after, id: after.ID, after: after}, err
	}
	index := -1
	for i, menu := range menus {
		if menu.ID == c.ID {
			index = i
			break
		}
	}
	if index < 0 {
		return operationResult{}, domain.ErrNotFound
	}
	before := menus[index]
	if c.Operation == domain.GetMenu {
		return operationResult{value: before}, nil
	}
	if before.Version != c.Version {
		return operationResult{}, domain.ErrConflict
	}
	if c.Operation == domain.DeleteMenu {
		for _, menu := range menus {
			if menu.ParentID != nil && *menu.ParentID == c.ID {
				return operationResult{}, domain.ErrConflict
			}
		}
		// 删除授权会改变角色直接菜单集合，因此推进对应角色的共享乐观版本。
		if _, err = m.tx.Exec(ctx, `UPDATE auth.roles SET version=version+1,updated_at=now() WHERE id IN (SELECT role_id FROM auth.role_menus WHERE menu_id=$1)`, c.ID); err != nil {
			return operationResult{}, err
		}
		if _, err = m.tx.Exec(ctx, "DELETE FROM auth.menus WHERE id=$1", c.ID); err != nil {
			return operationResult{}, err
		}
		return operationResult{id: c.ID, before: before}, nil
	}
	next := before
	patch := c.MenuChanges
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
	menus[index] = next
	if domain.ValidateMenus(menus) != nil {
		return operationResult{}, domain.ErrInput
	}
	after, err := scanMenu(m.tx.QueryRow(ctx, `UPDATE auth.menus SET parent_id=$2,title=$3,route=$4,sort_order=$5,hidden=$6,version=version+1,updated_at=now() WHERE id=$1 RETURNING `+menuColumns, c.ID, next.ParentID, next.Title, next.Route, next.SortOrder, next.Hidden))
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}

// roleMenus 从有界授权事实计算同 scope 祖先菜单并集；隐藏状态不参与授权计算。
func (m *managementTx) roleMenus(ctx context.Context, role domain.Role) (domain.RoleMenusView, int, error) {
	view := domain.RoleMenusView{RoleID: role.ID, Version: role.Version, DirectIDs: make([]string, 0), EffectiveIDs: make([]string, 0)}
	ancestors := map[string]bool{role.ID: true}
	for role.ParentID != nil {
		parent, ok := m.policy.Role(*role.ParentID)
		if !ok || parent.Scope != role.Scope || ancestors[parent.ID] {
			return view, 0, domain.ErrUnavailable
		}
		ancestors[parent.ID] = true
		role = parent
	}
	rows, err := m.tx.Query(ctx, "SELECT role_id::text,menu_id::text FROM auth.role_menus ORDER BY role_id,menu_id LIMIT 16385")
	if err != nil {
		return view, 0, err
	}
	defer rows.Close()
	count := 0
	effective := map[string]bool{}
	for rows.Next() {
		var roleID, menuID string
		if err = rows.Scan(&roleID, &menuID); err != nil {
			return view, 0, err
		}
		count++
		if roleID == view.RoleID {
			view.DirectIDs = append(view.DirectIDs, menuID)
		}
		if ancestors[roleID] {
			effective[menuID] = true
		}
	}
	if err = rows.Err(); err != nil {
		return view, 0, err
	}
	if count > 16384 {
		return view, 0, domain.ErrUnavailable
	}
	for id := range effective {
		view.EffectiveIDs = append(view.EffectiveIDs, id)
	}
	sort.Strings(view.EffectiveIDs)
	return view, count, nil
}

func (m *managementTx) setRoleMenus(ctx context.Context, c domain.Command, menus []domain.Menu) (operationResult, error) {
	role, err := m.mutableRole(c)
	if err != nil {
		return operationResult{}, err
	}
	known := map[string]bool{}
	for _, menu := range menus {
		known[menu.ID] = true
	}
	for _, id := range c.MenuIDs {
		if !known[id] {
			return operationResult{}, domain.ErrInput
		}
	}
	before, count, err := m.roleMenus(ctx, role)
	if err != nil {
		return operationResult{}, err
	}
	if count-len(before.DirectIDs)+len(c.MenuIDs) > 16384 {
		return operationResult{}, domain.ErrConflict
	}
	if _, err = m.tx.Exec(ctx, "DELETE FROM auth.role_menus WHERE role_id=$1", c.ID); err != nil {
		return operationResult{}, err
	}
	if _, err = m.tx.Exec(ctx, `INSERT INTO auth.role_menus(role_id,menu_id) SELECT $1,unnest($2::uuid[])`, c.ID, c.MenuIDs); err != nil {
		return operationResult{}, err
	}
	if _, err = m.tx.Exec(ctx, "UPDATE auth.roles SET version=version+1,updated_at=now() WHERE id=$1", c.ID); err != nil {
		return operationResult{}, err
	}
	role.Version++
	after, _, err := m.roleMenus(ctx, role)
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}
