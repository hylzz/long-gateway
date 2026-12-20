package admin

import (
	"context"
	"time"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const authorizationTimeout = 5 * time.Second

// AuthorizationExecutor 维护受保护用例的授权事务边界，不提供资源业务入口。
// 各资源服务共用此执行器，保证身份复查、授权、写入、版本推进与审计在同一事务内完成。
type AuthorizationExecutor struct {
	transactions domain.AuthorizationTransactions
	build        domain.PolicyBuilder
}

// NewAuthorizationExecutor 注入事务端口与策略构建器，不缓存可过期的授权快照。
func NewAuthorizationExecutor(transactions domain.AuthorizationTransactions, build domain.PolicyBuilder) *AuthorizationExecutor {
	return &AuthorizationExecutor{transactions: transactions, build: build}
}

// execute 校验用例输入并限定事务执行时间，业务动作由所属资源服务提供。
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

// authorizedResult 确认事务结果的类型，不向 HTTP 暴露任意类型执行入口。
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
