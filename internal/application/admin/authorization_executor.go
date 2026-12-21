package admin

import (
	"context"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const authorizationTimeout = 5 * time.Second

// AuthorizationExecutor 统一执行账号、角色和菜单操作的权限检查与数据库事务。
// 在同一事务内重新核对身份和权限，再执行具体操作；写操作还需检查最后管理员、
// 更新授权版本并记录审计，任一步失败则回滚。具体业务操作由对应服务提供。
type AuthorizationExecutor struct {
	transactions domain.AuthorizationTransactions
	build        domain.PolicyBuilder
}

// NewAuthorizationExecutor 接收数据库事务接口和权限策略构建函数；每次操作重新读取权限，不缓存旧权限。
func NewAuthorizationExecutor(transactions domain.AuthorizationTransactions, build domain.PolicyBuilder) *AuthorizationExecutor {
	return &AuthorizationExecutor{transactions: transactions, build: build}
}

// execute 检查请求参数并设置事务超时，再执行服务传入的具体操作。
func (m *AuthorizationExecutor) execute(ctx context.Context, actor domain.Identity, command domain.Command, action authorizedAction) (any, error) {
	if m == nil {
		return nil, domain.ErrUnavailable
	}
	if err := command.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, authorizationTimeout)
	defer cancel()
	return m.run(ctx, actor, command, action)
}

// authorizedResult 将事务执行结果转换为调用方声明的类型；执行失败或类型不符时返回零值和错误。
func authorizedResult[T any](result any, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	value, ok := result.(T)
	if !ok {
		return zero, domain.ErrUnavailable
	}
	return value, nil
}
