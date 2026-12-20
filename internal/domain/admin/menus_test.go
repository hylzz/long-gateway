package admin

import (
	"fmt"
	"reflect"
	"testing"
)

func TestMenuNavigation(t *testing.T) {
	parent, child, peer := "parent", "child", "peer"
	route := "/system"
	menus := []Menu{
		{ID: parent, Route: &route},
		{ID: child, ParentID: &parent, Route: &route, SortOrder: 2},
		{ID: peer, ParentID: &parent, Route: &route, SortOrder: 1},
	}
	tree, err := BuildMenuTree(menus, []string{child, peer}, true)
	if err != nil || len(tree.Items) != 1 {
		t.Fatalf("tree=%+v error=%v", tree, err)
	}
	root := tree.Items[0]
	if !root.ContainerOnly || root.Route != nil || len(root.Children) != 2 || root.Children[0].ID != peer {
		t.Fatalf("unexpected root %+v", root)
	}
	if menus[0].Route == nil {
		t.Fatal("input changed")
	}
	menus[0].Hidden = true
	tree, err = BuildMenuTree(menus, []string{child}, true)
	if err != nil || len(tree.Items) != 0 {
		t.Fatalf("hidden subtree: %+v %v", tree, err)
	}
	tree, err = BuildMenuTree(menus, nil, false)
	if err != nil || len(tree.Items) != 1 || len(tree.Items[0].Children) != 2 {
		t.Fatal("management tree must retain hidden nodes")
	}
	menus[0].Hidden = false
	menus[1].Hidden = true
	tree, err = BuildMenuTree(menus, []string{child}, true)
	if err != nil || len(tree.Items) != 0 {
		t.Fatal("empty ancestor container not pruned")
	}
	tree, err = BuildMenuTree(nil, nil, true)
	if err != nil || !reflect.DeepEqual(tree.Items, []MenuNode{}) {
		t.Fatal("empty tree must be []")
	}
}

func TestMenuGraphValidation(t *testing.T) {
	a, b := "a", "b"
	tests := []struct {
		name  string
		menus []Menu
	}{
		{"duplicate", []Menu{{ID: a}, {ID: a}}},
		{"orphan", []Menu{{ID: a, ParentID: &b}}},
		{"self", []Menu{{ID: a, ParentID: &a}}},
		{"cycle", []Menu{{ID: a, ParentID: &b}, {ID: b, ParentID: &a}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if ValidateMenus(tt.menus) == nil {
				t.Fatal("accepted invalid graph")
			}
		})
	}
	chain := make([]Menu, MaxMenuDepth+1)
	for i := range chain {
		chain[i].ID = fmt.Sprint(i)
		if i > 0 {
			chain[i].ParentID = &chain[i-1].ID
		}
	}
	if ValidateMenus(chain[:MaxMenuDepth]) != nil {
		t.Fatal("rejected depth boundary")
	}
	if ValidateMenus(chain) == nil {
		t.Fatal("accepted excessive depth")
	}
	if ValidateMenus(make([]Menu, MaxMenus+1)) == nil {
		t.Fatal("accepted excessive count")
	}
	if _, err := BuildMenuTree([]Menu{{ID: a}}, []string{b}, true); err == nil {
		t.Fatal("accepted dangling grant")
	}
}

func TestMenuInput(t *testing.T) {
	for _, route := range []string{"/", "/system/admin-users", "/中文"} {
		if !validMenuRoute(&route) {
			t.Errorf("rejected %q", route)
		}
	}
	for _, route := range []string{"", "https://evil.test", "//evil.test", "/a/../b", "/a/./b", "/%2f%2fevil", "/a?x=1", "/a#x", "/a\\b", "/a\n", "/\xff"} {
		if validMenuRoute(&route) {
			t.Errorf("accepted %q", route)
		}
	}
	id := "00000000-0000-4000-8000-000000000001"
	for _, ids := range [][]string{nil, {id, id}, {"bad"}} {
		if (Command{Operation: SetRoleMenus, ID: id, Version: 1, MenuIDs: ids}).Validate() == nil {
			t.Errorf("accepted %v", ids)
		}
	}
	if err := (Command{Operation: SetRoleMenus, ID: id, Version: 1, MenuIDs: []string{}}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (Command{Operation: UpdateMenu, ID: id, Version: 1, MenuChanges: &MenuChanges{ParentSet: true, RouteSet: true}}).Validate(); err != nil {
		t.Fatal(err)
	}
}
