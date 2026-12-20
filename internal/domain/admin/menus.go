package admin

import (
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ListMenus    Operation = "menus.list"
	GetMenu      Operation = "menus.get"
	CreateMenu   Operation = "menus.create"
	UpdateMenu   Operation = "menus.update"
	DeleteMenu   Operation = "menus.delete"
	GetRoleMenus Operation = "roles.menus.get"
	SetRoleMenus Operation = "roles.menus.set"
	CurrentMenus Operation = "menus.current"
	// MaxMenus 限制整棵导航树及单次授权规模，不对完整树做分页截断。
	MaxMenus = 256
	// MaxMenuDepth 限制菜单祖先链，包括节点本身。
	MaxMenuDepth = 32
)

// Menu 是全局导航定义；隐藏只影响导航，不改变任何 API 权限。
type Menu struct {
	ID        string    `json:"id"`         // 稳定菜单 UUID。
	Code      string    `json:"code"`       // 创建后不变的唯一代码。
	ParentID  *string   `json:"parent_id"`  // 空表示根节点。
	Title     string    `json:"title"`      // 非空展示标题。
	Route     *string   `json:"route"`      // 空表示纯分组，只接受站内绝对路径。
	SortOrder int       `json:"sort_order"` // 同级升序排列，相同值按 ID 排序。
	Hidden    bool      `json:"hidden"`     // 当前导航隐藏该节点及全部后代。
	Version   int64     `json:"version"`    // 乐观更新版本。
	CreatedAt time.Time `json:"created_at"` // 创建时间。
	UpdatedAt time.Time `json:"updated_at"` // 最近修改时间。
}

// NewMenu 定义菜单创建输入，菜单不归属某一 Tenant。
type NewMenu struct {
	Code      string  `json:"code"`       // 不可变标识，采用账号标识的 ASCII 格式。
	ParentID  *string `json:"parent_id"`  // 根节点可空。
	Title     string  `json:"title"`      // 展示标题。
	Route     *string `json:"route"`      // 分组节点可空。
	SortOrder int     `json:"sort_order"` // 非负的数据库 integer。
	Hidden    bool    `json:"hidden"`     // 初始导航隐藏状态。
}

// MenuChanges 区分父节点和路由的未提交与显式清空。
type MenuChanges struct {
	ParentSet bool    // 是否提交 parent_id。
	ParentID  *string // 空且 ParentSet 时移动为根节点。
	Title     *string // 未提交时保持原值。
	RouteSet  bool    // 是否提交 route。
	Route     *string // 空且 RouteSet 时改为纯分组。
	SortOrder *int    // 未提交时保持原顺序。
	Hidden    *bool   // 未提交时保持原隐藏状态。
}

// MenuNode 是完整管理树或当前导航树的节点。
type MenuNode struct {
	Menu
	ContainerOnly bool       `json:"container_only"` // 补齐的未授权祖先，仅作不可点击容器且 route 为空。
	Children      []MenuNode `json:"children"`       // 有序子树，叶节点为 []。
}

// MenuTree 返回完整树，不允许分页造成祖先丢失。
type MenuTree struct {
	Items []MenuNode `json:"items"` // 有序根节点；无可见菜单时为 []。
}

// RoleMenusView 区分直接菜单授权和同 scope 角色继承；不按 hidden 过滤授权事实。
type RoleMenusView struct {
	RoleID       string   `json:"role_id"`            // 目标角色。
	Version      int64    `json:"version"`            // 与角色修改及 API 权限修改共用版本。
	DirectIDs    []string `json:"direct_menu_ids"`    // 当前角色直接授权。
	EffectiveIDs []string `json:"effective_menu_ids"` // 当前角色及祖先的菜单并集。
}

func validMenuRoute(route *string) bool {
	if route == nil {
		return true
	}
	value := *route
	if !utf8.ValidString(value) || len(value) > 256 || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.ContainsRune(value, '\\') || strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || strings.ContainsAny(value, "?#") || parsed.Path != value {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func validateMenuCommand(c Command) error {
	switch c.Operation {
	case CreateMenu:
		m := c.NewMenu
		if m == nil || !ValidUsername(m.Code) || !validText(m.Title, 128, true) || !validOptionalID(m.ParentID) || !validMenuRoute(m.Route) || m.SortOrder < 0 || m.SortOrder > 2147483647 {
			return ErrInput
		}
	case UpdateMenu:
		m := c.MenuChanges
		if m == nil || (!m.ParentSet && m.Title == nil && !m.RouteSet && m.SortOrder == nil && m.Hidden == nil) {
			return ErrInput
		}
		if !validOptionalID(m.ParentID) || !validMenuRoute(m.Route) || m.Title != nil && !validText(*m.Title, 128, true) || m.SortOrder != nil && (*m.SortOrder < 0 || *m.SortOrder > 2147483647) {
			return ErrInput
		}
	case SetRoleMenus:
		if c.MenuIDs == nil || len(c.MenuIDs) > MaxMenus {
			return ErrInput
		}
		seen := map[string]bool{}
		for _, id := range c.MenuIDs {
			if !ValidID(id) || seen[id] {
				return ErrInput
			}
			seen[id] = true
		}
	}
	return nil
}

// ValidateMenus 验证完整树无环、无孤儿且不超限；不修改输入。
func ValidateMenus(menus []Menu) error {
	if len(menus) > MaxMenus {
		return ErrInput
	}
	index := make(map[string]Menu, len(menus))
	for _, menu := range menus {
		if _, ok := index[menu.ID]; ok {
			return ErrInput
		}
		index[menu.ID] = menu
	}
	for _, menu := range menus {
		seen := map[string]bool{}
		for depth := 0; ; depth++ {
			if depth >= MaxMenuDepth || seen[menu.ID] {
				return ErrInput
			}
			seen[menu.ID] = true
			if menu.ParentID == nil {
				break
			}
			parent, ok := index[*menu.ParentID]
			if !ok {
				return ErrInput
			}
			menu = parent
		}
	}
	return nil
}

// BuildMenuTree 构建稳定排序树；navigation 为真时补齐授权祖先、清除其路由并排除隐藏子树。
func BuildMenuTree(menus []Menu, assigned []string, navigation bool) (MenuTree, error) {
	result := MenuTree{Items: make([]MenuNode, 0)}
	if err := ValidateMenus(menus); err != nil {
		return result, err
	}
	index := make(map[string]Menu, len(menus))
	children := make(map[string][]Menu)
	for _, menu := range menus {
		index[menu.ID] = menu
		parent := ""
		if menu.ParentID != nil {
			parent = *menu.ParentID
		}
		children[parent] = append(children[parent], menu)
	}
	for parent := range children {
		sort.Slice(children[parent], func(i, j int) bool {
			a, b := children[parent][i], children[parent][j]
			if a.SortOrder == b.SortOrder {
				return a.ID < b.ID
			}
			return a.SortOrder < b.SortOrder
		})
	}
	direct := make(map[string]bool, len(assigned))
	included := make(map[string]bool)
	for _, id := range assigned {
		menu, ok := index[id]
		if !ok {
			return result, ErrInput
		}
		direct[id] = true
		for {
			included[menu.ID] = true
			if menu.ParentID == nil {
				break
			}
			menu = index[*menu.ParentID]
		}
	}
	var build func(string) []MenuNode
	build = func(parent string) []MenuNode {
		nodes := make([]MenuNode, 0)
		for _, menu := range children[parent] {
			if navigation && (menu.Hidden || !included[menu.ID]) {
				continue
			}
			node := MenuNode{Menu: menu, ContainerOnly: navigation && !direct[menu.ID], Children: build(menu.ID)}
			// 没有可见后代的补齐容器不出现在导航中；不授予原祖先路由。
			if node.ContainerOnly {
				node.Route = nil
				if len(node.Children) == 0 {
					continue
				}
			}
			nodes = append(nodes, node)
		}
		return nodes
	}
	result.Items = build("")
	return result, nil
}
