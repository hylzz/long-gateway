package admin

import "context"

// IdentityStore 提供同一事务内的账号、角色、授权版本和审计读写；是否允许初始化或改密由服务检查。
// 回调不得保留此对象，也不得启动异步任务。
type IdentityStore interface {
	Account(context.Context, string) (Account, error)
	ExistsUsername(context.Context, string) (bool, error)
	RoleByCode(context.Context, string) (Role, error)
	InsertRole(context.Context, Role) (Role, error)
	InsertAccount(context.Context, Account) error
	UpdatePassword(context.Context, string, string) error
	AdvanceAuthorization(context.Context) error
	AppendAudit(context.Context, AuditEvent) error
}

// SessionEpochStore 递增全局会话失效版本 session_epoch，使旧会话失效；不扫描或重建 Redis 会话。
type SessionEpochStore interface {
	AdvanceSessionEpoch(context.Context) error
}
