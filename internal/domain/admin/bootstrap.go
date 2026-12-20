package admin

// BootstrapRoleCode 是部署种子角色的稳定标识，不能按展示名查找。
const BootstrapRoleCode = "platform-admin"

// BootstrapRole 定义缺失时应创建的内置平台角色。
func BootstrapRole(id string) Role {
	return Role{ID: id, Code: BootstrapRoleCode, Name: "平台管理员", Scope: ScopePlatform, Builtin: true, Version: 1}
}

// CheckBootstrapRole 拒绝复用被修改为其他身份的同名角色，不覆盖既有配置。
func CheckBootstrapRole(role Role) error {
	if role.Code != BootstrapRoleCode || role.Scope != ScopePlatform || !role.Builtin || role.Delegatable {
		return ErrConflict
	}
	return nil
}

// BootstrapAccount 生成仅用于首次创建的账号，强制首次改密；不接收明文密码。
func BootstrapAccount(id, username, passwordHash string, role Role) Account {
	return Account{Identity: Identity{ID: id, Username: username, RoleID: role.ID, Scope: role.Scope, MustChangePassword: true},
		PasswordHash: passwordHash, Status: "active"}
}
