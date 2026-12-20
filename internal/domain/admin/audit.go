package admin

// AuditEvent 是随业务变更同事务提交的安全审计，禁止包含密码、哈希或令牌。
type AuditEvent struct {
	Actor        Identity // 当前事务重新确认的操作者。
	RequestID    string   // 请求关联标识。
	Action       string   // 稳定的业务动作名称。
	ResourceType string   // admin_user、role 或 menu。
	ResourceID   string   // 发生变更的对象。
	TenantID     *string  // 账号对象的客户；全局对象为空。
	OrgID        *string  // 账号对象的部门；全局对象为空。
	Before       any      // 变更前安全视图；创建时为空。
	After        any      // 变更后安全视图；删除时不包含凭证。
}
