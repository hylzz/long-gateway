package admin

import (
	"context"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// MenuService 处理全局菜单维护和当前账号的导航查询。
type MenuService struct {
	authorization *AuthorizationExecutor
}

// NewMenuService 创建菜单服务；authorization 为 nil 时，菜单查询和修改均返回不可用错误。
func NewMenuService(authorization *AuthorizationExecutor) *MenuService {
	return &MenuService{authorization: authorization}
}

// ListMenus 查询完整管理菜单树。
func (s *MenuService) ListMenus(ctx context.Context, actor domain.Identity) (domain.MenuTree, error) {
	return authorizedResult[domain.MenuTree](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.ListMenus}, s.listMenus))
}

// GetMenu 查询全局菜单详情。
func (s *MenuService) GetMenu(ctx context.Context, actor domain.Identity, id string) (domain.Menu, error) {
	return authorizedResult[domain.Menu](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.GetMenu, ID: id}, s.getMenu))
}

// CreateMenu 创建菜单，并检查加入该节点后的整棵菜单树是否存在循环、缺失父节点或超限。
func (s *MenuService) CreateMenu(ctx context.Context, actor domain.Identity, input domain.NewMenu, requestID string) (domain.Menu, error) {
	return authorizedResult[domain.Menu](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.CreateMenu, NewMenu: &input, RequestID: requestID}, s.createMenu))
}

// UpdateMenu 更新菜单属性并检查父子关系。
func (s *MenuService) UpdateMenu(ctx context.Context, actor domain.Identity, id string, version int64, patch domain.MenuChanges, requestID string) (domain.Menu, error) {
	return authorizedResult[domain.Menu](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.UpdateMenu, ID: id, Version: version, MenuChanges: &patch, RequestID: requestID}, s.updateMenu))
}

// DeleteMenu 删除叶节点并清理关联授权。
func (s *MenuService) DeleteMenu(ctx context.Context, actor domain.Identity, id string, version int64, requestID string) error {
	_, err := s.authorization.execute(ctx, actor, domain.Command{Operation: domain.DeleteMenu, ID: id, Version: version, RequestID: requestID}, s.deleteMenu)
	return err
}

// CurrentMenus 查询当前账号的有效导航。
func (s *MenuService) CurrentMenus(ctx context.Context, actor domain.Identity) (domain.MenuTree, error) {
	return authorizedResult[domain.MenuTree](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.CurrentMenus}, s.currentMenus))
}

func (s *MenuService) listMenus(ctx context.Context, tx *authorizationContext, _ domain.Command) (operationResult, error) {
	menus, err := tx.loadMenus(ctx)
	if err != nil {
		return operationResult{}, err
	}
	tree, err := domain.BuildMenuTree(menus, nil, false)
	return operationResult{value: tree}, err
}

func (s *MenuService) currentMenus(ctx context.Context, tx *authorizationContext, _ domain.Command) (operationResult, error) {
	menus, err := tx.loadMenus(ctx)
	if err != nil {
		return operationResult{}, err
	}
	role, err := tx.authority.CurrentRole()
	if err != nil {
		return operationResult{}, err
	}
	grants, err := tx.store.MenuGrants(ctx)
	if err != nil {
		return operationResult{}, err
	}
	view, err := tx.authority.RoleMenus(role, grants)
	if err != nil {
		return operationResult{}, err
	}
	tree, err := domain.BuildMenuTree(menus, view.EffectiveIDs, true)
	if err != nil {
		return operationResult{}, domain.ErrUnavailable
	}
	return operationResult{value: tree}, nil
}

func (s *MenuService) createMenu(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	menus, err := tx.loadMenus(ctx)
	if err != nil {
		return operationResult{}, err
	}
	next, err := domain.NewMenuCandidate(uuid.NewString(), *c.NewMenu, menus)
	if err != nil {
		return operationResult{}, err
	}
	after, err := tx.store.InsertMenu(ctx, next)
	return operationResult{value: after, id: after.ID, after: after}, err
}

func (s *MenuService) menuChange(ctx context.Context, tx *authorizationContext, c domain.Command) (domain.Menu, []domain.Menu, error) {
	menus, err := tx.loadMenus(ctx)
	if err != nil {
		return domain.Menu{}, nil, err
	}
	before, err := domain.MenuByID(menus, c.ID)
	if err != nil {
		return before, nil, err
	}
	return before, menus, domain.CheckVersion(before.Version, c.Version)
}

func (s *MenuService) updateMenu(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	before, menus, err := s.menuChange(ctx, tx, c)
	if err != nil {
		return operationResult{}, err
	}
	next, err := domain.ChangeMenu(before, *c.MenuChanges, menus)
	if err != nil {
		return operationResult{}, err
	}
	after, err := tx.store.UpdateMenu(ctx, next)
	return operationResult{value: after, id: c.ID, before: before, after: after}, err
}

func (s *MenuService) deleteMenu(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	before, menus, err := s.menuChange(ctx, tx, c)
	if err != nil {
		return operationResult{}, err
	}
	if err = domain.CheckDeleteMenu(c.ID, menus); err != nil {
		return operationResult{}, err
	}
	if err = tx.store.DeleteMenu(ctx, c.ID, c.Version); err != nil {
		return operationResult{}, err
	}
	return operationResult{id: c.ID, before: before}, nil
}

func (s *MenuService) getMenu(ctx context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	menus, err := tx.loadMenus(ctx)
	if err != nil {
		return operationResult{}, err
	}
	value, err := domain.MenuByID(menus, c.ID)
	return operationResult{value: value}, err
}
