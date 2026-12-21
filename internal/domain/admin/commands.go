package admin

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

var (
	// ErrForbidden 表示当前 API 权限或数据范围不允许该操作。
	ErrForbidden = errors.New("admin permission denied")
	// ErrNotFound 表示按资源 ID 和允许的数据范围未查到记录；不区分记录不存在还是无权访问。
	ErrNotFound = errors.New("admin resource not found")
	// ErrConflict 表示重名、引用、乐观版本或系统安全约束冲突。
	ErrConflict = errors.New("admin resource conflict")
	// ErrInput 表示请求参数的格式、取值或数量不符合管理接口要求。
	ErrInput = errors.New("invalid admin request")
)

// Operation 标识查询账号、创建角色等具体管理操作；每个操作对应固定的 HTTP 方法和路由模板，用于检查 API 权限。
type Operation string

const (
	ListUsers      Operation = "users.list"
	GetUser        Operation = "users.get"
	CreateUser     Operation = "users.create"
	UpdateUser     Operation = "users.update"
	DeleteUser     Operation = "users.delete"
	ListRoles      Operation = "roles.list"
	GetRole        Operation = "roles.get"
	CreateRole     Operation = "roles.create"
	UpdateRole     Operation = "roles.update"
	DeleteRole     Operation = "roles.delete"
	GetPermissions Operation = "roles.permissions.get"
	SetPermissions Operation = "roles.permissions.set"
	ListAPIs       Operation = "apis.list"
)

// Route 返回该操作对应的 HTTP 方法和路由模板；未知操作返回两个空字符串。
func (op Operation) Route() (method, path string) {
	switch op {
	case ListUsers:
		return "GET", "/admin/v1/admin-users"
	case GetUser:
		return "GET", "/admin/v1/admin-users/:id"
	case CreateUser:
		return "POST", "/admin/v1/admin-users"
	case UpdateUser:
		return "PATCH", "/admin/v1/admin-users/:id"
	case DeleteUser:
		return "DELETE", "/admin/v1/admin-users/:id"
	case ListRoles:
		return "GET", "/admin/v1/roles"
	case GetRole:
		return "GET", "/admin/v1/roles/:id"
	case CreateRole:
		return "POST", "/admin/v1/roles"
	case UpdateRole:
		return "PATCH", "/admin/v1/roles/:id"
	case DeleteRole:
		return "DELETE", "/admin/v1/roles/:id"
	case GetPermissions:
		return "GET", "/admin/v1/roles/:id/permissions"
	case SetPermissions:
		return "POST", "/admin/v1/roles/:id/permissions"
	case ListAPIs:
		return "GET", "/admin/v1/apis"
	case ListMenus:
		return "GET", "/admin/v1/menus"
	case GetMenu:
		return "GET", "/admin/v1/menus/:id"
	case CreateMenu:
		return "POST", "/admin/v1/menus"
	case UpdateMenu:
		return "PATCH", "/admin/v1/menus/:id"
	case DeleteMenu:
		return "DELETE", "/admin/v1/menus/:id"
	case GetRoleMenus:
		return "GET", "/admin/v1/roles/:id/menus"
	case SetRoleMenus:
		return "POST", "/admin/v1/roles/:id/menus"
	case CurrentMenus:
		return "GET", "/admin/v1/menus/current"
	default:
		return "", ""
	}
}

// Writes 根据操作的 HTTP 方法判断是否需要写事务；GET 使用只读事务，其他方法使用授权写锁。
func (op Operation) Writes() bool { method, _ := op.Route(); return method != "GET" }

// Permission 是版本化目录中的 API 权限，不接受客户端自行创建路径。
type Permission struct {
	ID          string `json:"id"`          // 稳定权限 UUID。
	Path        string `json:"path"`        // Gin 路由模板，精确匹配，不含通配授权。
	Method      string `json:"method"`      // 单个大写 HTTP 方法。
	Group       string `json:"group"`       // 控制台展示分组。
	Description string `json:"description"` // 权限用途。
}

// Role 是平台维护的全局角色定义；角色继承不改变账号的数据归属。
type Role struct {
	ID            string    `json:"id"`             // 稳定角色 UUID。
	Code          string    `json:"code"`           // 不可变角色代码。
	Name          string    `json:"name"`           // 角色展示名。
	Scope         string    `json:"scope"`          // 创建后固定的四类数据范围。
	ParentID      *string   `json:"parent_id"`      // 同 scope 的直接父角色，空表示无父角色。
	Delegatable   bool      `json:"delegatable"`    // 是否可由租户内管理员委派。
	Builtin       bool      `json:"is_builtin"`     // 内置角色的安全语义只能由迁移更新。
	DefaultRouter *string   `json:"default_router"` // 导航提示，不授予 API 权限。
	Version       int64     `json:"version"`        // 乐观更新版本。
	CreatedAt     time.Time `json:"created_at"`     // 创建时间。
	UpdatedAt     time.Time `json:"updated_at"`     // 最近修改时间。
}

// ManagedUser 是账号管理视图，不包含哈希、会话或其他凭证正文。
type ManagedUser struct {
	Identity
	Status    string    `json:"status"`     // active 或 disabled；软删除账号不出现在管理查询中。
	Version   int64     `json:"version"`    // 乐观更新版本。
	CreatedAt time.Time `json:"created_at"` // 创建时间。
	UpdatedAt time.Time `json:"updated_at"` // 最近修改时间。
}

// RolePermission 记录角色直接关联的一个 API 权限；Casbin 根据这些关联构建策略，不单独保存另一份授权。
type RolePermission struct {
	RoleID       string // 直接获得授权的角色 UUID。
	PermissionID string // 版本化 API 目录中的权限 UUID。
}

// PolicyData 保存同一数据库事务读取的授权版本、角色、API 目录和直接权限关联；集合有数量上限，交给策略后不得修改。
type PolicyData struct {
	Version     int64            // 与快照中账号使用同一授权版本。
	Roles       []Role           // 包括父角色的完整角色集合。
	Permissions []Permission     // 当前版本的 API 目录。
	Grants      []RolePermission // 各角色直接授权，不含派生继承。
}

// Policy 判断角色的 API 权限，并查询角色和有效权限；构建后只读，检查失败时不得放行。
type Policy interface {
	Allows(roleID, method, path string) (bool, error)
	Role(id string) (Role, bool)
	PermissionIDs(roleID string) []string
}

// PolicyBuilder 根据数据库读取的角色和权限构建只读策略；具体实现由 internal/app 创建并传入。
type PolicyBuilder func(PolicyData) (Policy, error)

// NewUser 保存创建账号的参数；服务保存前清除 Password，仅将 PasswordHash 交给存储；密码及哈希不进入响应。
type NewUser struct {
	Username     string  `json:"username"`  // 全局唯一、删除后不复用。
	Password     string  `json:"-"`         // 输入明文，不能记录或序列化。
	PasswordHash string  `json:"-"`         // 应用层生成的哈希，持久层只接收此字段。
	Nickname     string  `json:"nickname"`  // 可空展示名。
	RoleID       string  `json:"role_id"`   // 初始角色。
	TenantID     *string `json:"tenant_id"` // 平台账号为空，其他账号必须指定。
	OrgID        *string `json:"org_id"`    // 与 Tenant 匹配的单一归属部门。
}

// UserChanges 只允许修改展示名、角色、安全状态，不提供用户名或部门迁移入口。
type UserChanges struct {
	Nickname           *string `json:"nickname,omitempty"`             // 缺失时保持原值，空串清除展示名。
	RoleID             *string `json:"role_id,omitempty"`              // 变更角色时失效现有会话。
	Status             *string `json:"status,omitempty"`               // active/disabled；不能复活软删除账号。
	MustChangePassword *bool   `json:"must_change_password,omitempty"` // 只允许设置 true，清除必须本人成功改密。
}

// NewRole 定义非内置角色的创建输入。
type NewRole struct {
	Code          string  `json:"code"`           // 不可变小写 ASCII 代码。
	Name          string  `json:"name"`           // 非空展示名。
	Scope         string  `json:"scope"`          // 不可变数据范围。
	ParentID      *string `json:"parent_id"`      // 可空的同 scope 父角色。
	Delegatable   bool    `json:"delegatable"`    // platform 范围必须为 false。
	DefaultRouter string  `json:"default_router"` // 空串表示没有导航提示。
}

// RoleChanges 保留父角色的缺失/显式清空语义，避免 PATCH 意外断开继承。
type RoleChanges struct {
	Name          *string `json:"name,omitempty"`           // 缺失保持原名。
	ParentSet     bool    `json:"-"`                        // 是否提交了 parent_id。
	ParentID      *string `json:"parent_id,omitempty"`      // ParentSet 为 true 且为空时清除父角色。
	Delegatable   *bool   `json:"delegatable,omitempty"`    // 内置角色不允许修改。
	DefaultRouter *string `json:"default_router,omitempty"` // 空串清除导航提示。
}

// Command 保存一次管理操作的参数；更新、删除或整组替换授权时，Version 必须等于数据库当前版本。
type Command struct {
	NewMenu       *NewMenu     // 仅用于创建导航菜单。
	MenuChanges   *MenuChanges // 仅用于修改菜单。
	MenuIDs       []string     // 角色菜单直接授权，显式 [] 清空。
	Operation     Operation    // 由服务固定指定的操作标识，不能由 HTTP 请求任意指定。
	ID            string       // 路由中的目标资源 UUID。
	Version       int64        // 乐观更新版本，创建和查询时不使用。
	Page          int          // 从 1 开始的页码。
	PageSize      int          // 1–100，限制单次读取规模。
	TenantID      *string      // 可选列表过滤，只能缩小数据范围。
	OrgID         *string      // 可选列表部门过滤。
	NewUser       *NewUser     // 仅用于创建账号。
	UserChanges   *UserChanges // 仅用于更新账号。
	NewRole       *NewRole     // 仅用于创建角色。
	RoleChanges   *RoleChanges // 仅用于更新角色。
	PermissionIDs []string     // 整组替换的直接权限 ID，空集合撤销全部直接授权。
	RequestID     string       // 关联审计，不作为幂等键。
}

// PageResult 保存一页查询结果，Total 是同一次一致性读取中符合条件的总行数。
type PageResult[T any] struct {
	Items    []T `json:"items"`     // 当前页，空页为 []。
	Total    int `json:"total"`     // 满足范围和过滤的总数。
	Page     int `json:"page"`      // 当前页码。
	PageSize int `json:"page_size"` // 页大小。
}

// GrantsView 区分直接与继承权限，替换接口只修改 DirectIDs。
type GrantsView struct {
	RoleID       string   `json:"role_id"`                  // 被查询的角色。
	Version      int64    `json:"version"`                  // 替换权限时必须提交此版本。
	DirectIDs    []string `json:"direct_permission_ids"`    // 直接授权。
	EffectiveIDs []string `json:"effective_permission_ids"` // 包含同 scope 父角色继承权限。
}

// ValidID 只接受规范非零 UUID，避免外部输入进入 SQL 类型转换错误路径。
func ValidID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}
func validOptionalID(value *string) bool { return value == nil || ValidID(*value) }
func validText(value string, max int, required bool) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= max && (!required || strings.TrimSpace(value) != "")
}
func validScope(value string) bool {
	return value == ScopePlatform || value == ScopeTenant || value == ScopeOrg || value == ScopeApp
}
func validRouter(value string) bool {
	return value == "" || len(value) <= 128 && strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//")
}

// Validate 检查管理操作参数的格式、取值和数量上限；权限、版本及资源状态须在数据库事务内另行检查。
func (c Command) Validate() error {
	method, _ := c.Operation.Route()
	if method == "" || !validOptionalID(c.TenantID) || !validOptionalID(c.OrgID) {
		return ErrInput
	}
	switch c.Operation {
	case ListUsers, ListRoles, ListAPIs:
		if c.Page < 1 || c.Page > 1000000 || c.PageSize < 1 || c.PageSize > 100 {
			return ErrInput
		}
	case GetUser, GetRole, GetPermissions, GetMenu, GetRoleMenus:
		if !ValidID(c.ID) {
			return ErrInput
		}
	case DeleteUser, DeleteRole, SetPermissions, UpdateUser, UpdateRole, UpdateMenu, DeleteMenu, SetRoleMenus:
		if !ValidID(c.ID) || c.Version < 1 {
			return ErrInput
		}
	}
	switch c.Operation {
	case CreateUser:
		u := c.NewUser
		if u == nil || !ValidUsername(u.Username) || !ValidNewPassword(u.Password) || !validText(u.Nickname, 128, false) || !ValidID(u.RoleID) || !validOptionalID(u.TenantID) || !validOptionalID(u.OrgID) {
			return ErrInput
		}
	case UpdateUser:
		u := c.UserChanges
		if u == nil || u.Nickname == nil && u.RoleID == nil && u.Status == nil && u.MustChangePassword == nil {
			return ErrInput
		}
		if u.Nickname != nil && !validText(*u.Nickname, 128, false) || u.RoleID != nil && !ValidID(*u.RoleID) || u.Status != nil && *u.Status != "active" && *u.Status != "disabled" || u.MustChangePassword != nil && !*u.MustChangePassword {
			return ErrInput
		}
	case CreateRole:
		r := c.NewRole
		if r == nil || !ValidUsername(r.Code) || !validText(r.Name, 128, true) || !validScope(r.Scope) || !validOptionalID(r.ParentID) || !validRouter(r.DefaultRouter) || r.Scope == ScopePlatform && r.Delegatable {
			return ErrInput
		}
	case UpdateRole:
		r := c.RoleChanges
		if r == nil || r.Name == nil && !r.ParentSet && r.Delegatable == nil && r.DefaultRouter == nil {
			return ErrInput
		}
		if r.Name != nil && !validText(*r.Name, 128, true) || !validOptionalID(r.ParentID) || r.DefaultRouter != nil && !validRouter(*r.DefaultRouter) {
			return ErrInput
		}
	case SetPermissions:
		if len(c.PermissionIDs) > 256 || c.PermissionIDs == nil {
			return ErrInput
		}
		seen := map[string]bool{}
		for _, id := range c.PermissionIDs {
			if !ValidID(id) || seen[id] {
				return ErrInput
			}
			seen[id] = true
		}
	}
	return validateMenuCommand(c)
}
