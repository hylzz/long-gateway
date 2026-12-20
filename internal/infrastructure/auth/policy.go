package auth

import (
	"sort"
	"sync"

	"github.com/casbin/casbin/v2"
	"github.com/casbin/casbin/v2/model"
	defaultrolemanager "github.com/casbin/casbin/v2/rbac/default-role-manager"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

const maxRoleDepth = 32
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
	mu        sync.Mutex
	enforcer  *casbin.Enforcer
	roles     map[string]domain.Role
	effective map[string][]string
}

// NewPolicy 从一个有界、一致的 PG 快照构建只读 Casbin 策略；非法继承关系拒绝加载。
func NewPolicy(data domain.PolicyData) (domain.Policy, error) {
	if data.Version < 0 || len(data.Roles) > 1024 || len(data.Permissions) > 256 || len(data.Grants) > 16384 {
		return nil, domain.ErrUnavailable
	}
	p := &policy{roles: make(map[string]domain.Role), effective: make(map[string][]string)}
	permissions := make(map[string]domain.Permission)
	for _, r := range data.Roles {
		if _, ok := p.roles[r.ID]; ok {
			return nil, domain.ErrUnavailable
		}
		p.roles[r.ID] = cloneRole(r)
	}
	for _, permission := range data.Permissions {
		if _, ok := permissions[permission.ID]; ok {
			return nil, domain.ErrUnavailable
		}
		permissions[permission.ID] = permission
	}
	direct := make(map[string]map[string]bool)
	for _, grant := range data.Grants {
		if _, ok := p.roles[grant.RoleID]; !ok {
			return nil, domain.ErrUnavailable
		}
		if _, ok := permissions[grant.PermissionID]; !ok {
			return nil, domain.ErrUnavailable
		}
		if direct[grant.RoleID] == nil {
			direct[grant.RoleID] = make(map[string]bool)
		}
		direct[grant.RoleID][grant.PermissionID] = true
	}
	// 在调用 RBAC 库前验证全图，不让循环、跨 scope 或截断的祖先链隐式授予权限。
	for id, role := range p.roles {
		visited := map[string]bool{}
		effective := map[string]bool{}
		current := role
		for depth := 0; ; depth++ {
			if depth >= maxRoleDepth || visited[current.ID] {
				return nil, domain.ErrUnavailable
			}
			visited[current.ID] = true
			for permissionID := range direct[current.ID] {
				effective[permissionID] = true
			}
			if current.ParentID == nil {
				break
			}
			parent, ok := p.roles[*current.ParentID]
			if !ok || parent.Scope != role.Scope {
				return nil, domain.ErrUnavailable
			}
			current = parent
		}
		ids := make([]string, 0, len(effective))
		for permissionID := range effective {
			ids = append(ids, permissionID)
		}
		sort.Strings(ids)
		p.effective[id] = ids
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
	e.SetRoleManager(defaultrolemanager.NewRoleManager(maxRoleDepth + 1))
	for _, role := range p.roles {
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
func (p *policy) Role(id string) (domain.Role, bool) { r, ok := p.roles[id]; return cloneRole(r), ok }
func (p *policy) PermissionIDs(roleID string) []string {
	return append([]string{}, p.effective[roleID]...)
}
func cloneRole(r domain.Role) domain.Role {
	if r.ParentID != nil {
		id := *r.ParentID
		r.ParentID = &id
	}
	if r.DefaultRouter != nil {
		path := *r.DefaultRouter
		r.DefaultRouter = &path
	}
	return r
}
