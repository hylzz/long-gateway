package admin

import (
	"context"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// PermissionCatalog 编排 API 权限目录查询，不承担角色授权或菜单维护。
type PermissionCatalog struct {
	authorization *AuthorizationExecutor
}

// NewPermissionCatalog 注入授权事务执行器；执行器为空时用例返回不可用。
func NewPermissionCatalog(authorization *AuthorizationExecutor) *PermissionCatalog {
	return &PermissionCatalog{authorization: authorization}
}

// ListAPIs 分页查询可见 API 权限目录。
func (s *PermissionCatalog) ListAPIs(ctx context.Context, actor domain.Identity, query domain.PageQuery) (domain.PageResult[domain.Permission], error) {
	return authorizedResult[domain.PageResult[domain.Permission]](s.authorization.execute(ctx, actor, domain.Command{Operation: domain.ListAPIs, Page: query.Page, PageSize: query.PageSize}, s.listAPIs))
}

func (s *PermissionCatalog) listAPIs(_ context.Context, tx *authorizationContext, c domain.Command) (operationResult, error) {
	value, err := tx.authority.ListAPIs(c)
	return operationResult{value: value}, err
}
