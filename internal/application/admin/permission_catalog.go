package admin

import (
	"context"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// PermissionCatalog 查询当前账号可见的 API 权限目录，不修改角色授权或菜单。
type PermissionCatalog struct {
	authorization *AuthorizationExecutor
}

// NewPermissionCatalog 创建权限目录查询服务；authorization 为 nil 时，查询返回不可用错误。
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
