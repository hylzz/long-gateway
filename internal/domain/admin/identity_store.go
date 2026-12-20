package admin

import "context"

// IdentityStore 只提供身份事务内的事实读写，不决定初始化或改密是否允许。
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

// SessionEpochStore 提供恢复后的全局会话代际写入；不扫描或重建 Redis 会话。
type SessionEpochStore interface {
	AdvanceSessionEpoch(context.Context) error
}
