package admin

const (
	// MaxOrgDepth 限制部门树的相对深度；根节点为 0，合法深度必须小于此值。
	MaxOrgDepth = 32
	// MaxOrgSubtree 是一次权限范围最多展开的部门数。
	MaxOrgSubtree = 10000
)

// OrgTraversal 是递归查询返回的一条部门记录，包含相对深度和是否检测到循环，供权限范围校验使用。
type OrgTraversal struct {
	ID    string // 部门标识。
	Depth int    // 从所属部门开始的相对深度。
	Cycle bool   // 此路径是否重复访问同一部门。
}

// OrgSubtreeIDs 提取部门标识；查询结果为空、包含循环或超过数量及深度限制时返回错误，不使用不完整结果授权。
func OrgSubtreeIDs(nodes []OrgTraversal) ([]string, error) {
	if len(nodes) == 0 {
		return nil, ErrInvalid
	}
	if len(nodes) > MaxOrgSubtree {
		return nil, ErrUnavailable
	}
	ids := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if node.Cycle || node.Depth >= MaxOrgDepth {
			return nil, ErrUnavailable
		}
		ids = append(ids, node.ID)
	}
	return ids, nil
}
