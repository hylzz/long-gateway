package admin

import "sort"

// MaxRoleDepth 是角色继承链的节点数上限，超出时不返回截断权限。
const MaxRoleDepth = 32

// PolicySnapshot 保存已验证的只读角色图和有效 API 权限，不依赖任何策略框架。
type PolicySnapshot struct {
	roles     map[string]Role
	effective map[string][]string
}

// NewPolicySnapshot 验证完整角色图及授权引用，计算同 scope 继承权限并隔离来源数据。
func NewPolicySnapshot(data PolicyData) (*PolicySnapshot, error) {
	if data.Version < 0 || len(data.Roles) > 1024 || len(data.Permissions) > 256 || len(data.Grants) > 16384 {
		return nil, ErrUnavailable
	}
	p := &PolicySnapshot{roles: make(map[string]Role), effective: make(map[string][]string)}
	permissions := make(map[string]Permission)
	for _, r := range data.Roles {
		if _, ok := p.roles[r.ID]; ok {
			return nil, ErrUnavailable
		}
		p.roles[r.ID] = clonePolicyRole(r)
	}
	for _, permission := range data.Permissions {
		if _, ok := permissions[permission.ID]; ok {
			return nil, ErrUnavailable
		}
		permissions[permission.ID] = permission
	}
	direct := make(map[string]map[string]bool)
	for _, grant := range data.Grants {
		if _, ok := p.roles[grant.RoleID]; !ok {
			return nil, ErrUnavailable
		}
		if _, ok := permissions[grant.PermissionID]; !ok {
			return nil, ErrUnavailable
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
			if depth >= MaxRoleDepth || visited[current.ID] {
				return nil, ErrUnavailable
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
				return nil, ErrUnavailable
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
	return p, nil
}

// Role 返回角色副本，调用方修改不会影响快照。
func (p *PolicySnapshot) Role(id string) (Role, bool) {
	r, ok := p.roles[id]
	return clonePolicyRole(r), ok
}

// PermissionIDs 返回排序后的有效权限副本，包含同 scope 祖先权限。
func (p *PolicySnapshot) PermissionIDs(roleID string) []string {
	return append([]string{}, p.effective[roleID]...)
}
func clonePolicyRole(r Role) Role {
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
