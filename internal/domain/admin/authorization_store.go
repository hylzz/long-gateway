package admin

import "context"

// UserScope 是领域授权产生的数据读取边界；仓储必须在 SQL 中落实，不能先全量读取再过滤。
type UserScope struct {
	All        bool     // 平台范围，可跨客户读取。
	TenantID   *string  // 非平台账号的固定客户。
	TenantWide bool     // 客户管理员可读取该客户全部部门。
	OrgIDs     []string // 部门管理员允许读取的部门子树。
}

// PageQuery 是有界分页输入，不包含业务操作选择。
type PageQuery struct {
	Page     int // 从 1 开始的页码。
	PageSize int // 1–100 的页大小。
}

// UserQuery 是账号列表的缩小范围条件，不能扩大 UserScope。
type UserQuery struct {
	PageQuery         // 有界分页。
	TenantID  *string // 可选的客户过滤。
	OrgID     *string // 可选的部门过滤。
}

// MenuGrant 是角色直接持有的菜单关联，不包含继承展开结果。
type MenuGrant struct {
	RoleID string // 持有直接授权的角色。
	MenuID string // 被授权的菜单。
}

// AuthorizationTransactions 在同一存储事务内执行应用用例；回调失败或提交失败均返回错误。
// write 为真时必须在回调前取得授权写锁及代际行锁；回调不得保留 store 或启动异步任务。
type AuthorizationTransactions interface {
	WithinTransaction(context.Context, bool, func(AuthorizationStore) error) error
}

// AuthorizationStore 只暴露当前事务的读写能力，不解释 Operation 或决定业务权限。
// 所有读写必须使用同一事务；写操作遇到过期 version 返回 ErrConflict。
type AuthorizationStore interface {
	Account(context.Context, string) (Account, error)
	PolicyData(context.Context) (PolicyData, error)
	OrgSubtree(context.Context, string, string) ([]string, error)
	OrgTenant(context.Context, string) (string, error)
	User(context.Context, UserScope, string) (ManagedUser, error)
	Users(context.Context, UserScope, UserQuery) (PageResult[ManagedUser], error)
	InsertUser(context.Context, string, NewUser, string) error
	UpdateUser(context.Context, ManagedUser, bool) error
	DeleteUser(context.Context, string, int64) error
	InsertRole(context.Context, Role) (Role, error)
	UpdateRole(context.Context, Role) (Role, error)
	DeleteRole(context.Context, string, int64) error
	ReplacePermissions(context.Context, string, int64, []string) error
	Menus(context.Context) ([]Menu, error)
	InsertMenu(context.Context, Menu) (Menu, error)
	UpdateMenu(context.Context, Menu) (Menu, error)
	DeleteMenu(context.Context, string, int64) error
	MenuGrants(context.Context) ([]MenuGrant, error)
	ReplaceMenus(context.Context, string, int64, []string) error
	ActivePlatformRoles(context.Context) ([]string, error)
	AdvanceAuthorization(context.Context) error
	AppendAudit(context.Context, AuditEvent) error
}
