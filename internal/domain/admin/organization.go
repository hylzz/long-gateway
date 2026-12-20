package admin

const (
	// MaxOrgDepth 是部门遍历的排他深度上界；根节点深度为零。
	MaxOrgDepth = 32
	// MaxOrgSubtree 是一次权限范围最多展开的部门数。
	MaxOrgSubtree = 10000
)

// OrgTraversal 是存储返回的部门遍历事实，由领域层判断能否作为完整授权范围。
type OrgTraversal struct {
	ID    string // 部门标识。
	Depth int    // 从所属部门开始的相对深度。
	Cycle bool   // 此路径是否重复访问同一部门。
}

// OrgSubtreeIDs 拒绝循环、截断及缺失根节点，不以不完整部门集合降级授权。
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
