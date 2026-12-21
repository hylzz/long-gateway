package auth

import (
	"sync"

	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
	defaultrolemanager "github.com/casbin/casbin/v2/rbac/default-role-manager"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const policyModel = `
[request_definition]
r = sub, obj, act
[policy_definition]
p = sub, obj, act
[role_definition]
g = _, _
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = g(r.sub, p.sub) && r.obj == p.obj && r.act == p.act
`

// policy 的 enforcer 构建后不再修改；互斥锁也覆盖 Casbin 内部可能进行的惰性缓存。
type policy struct {
	mu       sync.Mutex
	enforcer *casbin.Enforcer
	snapshot *domain.PolicySnapshot
}

// NewPolicy 根据同一数据库事务读取的角色和权限构建只读 Casbin 策略；检查数量上限及继承关系，数据不合法则返回错误。
func NewPolicy(data domain.PolicyData) (domain.Policy, error) {
	snapshot, err := domain.NewPolicySnapshot(data)
	if err != nil {
		return nil, err
	}
	p := &policy{snapshot: snapshot}
	permissions := make(map[string]domain.Permission, len(data.Permissions))
	for _, permission := range data.Permissions {
		permissions[permission.ID] = permission
	}
	m, err := model.NewModelFromString(policyModel)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	e, err := casbin.NewEnforcer(m)
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	e.EnableAutoSave(false)
	e.EnableAutoBuildRoleLinks(false)
	e.SetRoleManager(defaultrolemanager.NewRoleManager(domain.MaxRoleDepth + 1))
	for _, role := range data.Roles {
		if role.ParentID != nil {
			if _, err = e.AddGroupingPolicy(role.ID, *role.ParentID); err != nil {
				return nil, domain.ErrUnavailable
			}
		}
	}
	for _, grant := range data.Grants {
		permission := permissions[grant.PermissionID]
		if _, err = e.AddPolicy(grant.RoleID, permission.Path, permission.Method); err != nil {
			return nil, domain.ErrUnavailable
		}
	}
	if err = e.BuildRoleLinks(); err != nil {
		return nil, domain.ErrUnavailable
	}
	p.enforcer = e
	return p, nil
}

func (p *policy) Allows(roleID, method, path string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	allowed, err := p.enforcer.Enforce(roleID, path, method)
	if err != nil {
		return false, domain.ErrUnavailable
	}
	return allowed, nil
}
func (p *policy) Role(id string) (domain.Role, bool) { return p.snapshot.Role(id) }
func (p *policy) PermissionIDs(roleID string) []string {
	return p.snapshot.PermissionIDs(roleID)
}
