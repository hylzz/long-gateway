package admin

import (
	"fmt"
	"testing"
)

func TestPolicySnapshotIsIndependentAndScoped(t *testing.T) {
	parent := "parent"
	data := PolicyData{Roles: []Role{{ID: parent, Scope: ScopeOrg}, {ID: "child", Scope: ScopeOrg, ParentID: &parent}},
		Permissions: []Permission{{ID: "read"}}, Grants: []RolePermission{{RoleID: parent, PermissionID: "read"}}}
	snapshot, err := NewPolicySnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	ids := snapshot.PermissionIDs("child")
	if len(ids) != 1 || ids[0] != "read" {
		t.Fatal(ids)
	}
	ids[0] = "changed"
	role, ok := snapshot.Role("child")
	if !ok {
		t.Fatal("missing child")
	}
	*role.ParentID = "changed"
	data.Roles[0].Scope = ScopePlatform
	child, _ := snapshot.Role("child")
	if snapshot.PermissionIDs("child")[0] != "read" || *child.ParentID != "parent" {
		t.Fatal("snapshot leaked mutable state")
	}
	if _, err := NewPolicySnapshot(data); err == nil {
		t.Fatal("cross-scope inheritance accepted")
	}
	data.Roles[0].Scope = ScopeOrg
	data.Roles[0].ParentID = &data.Roles[1].ID
	if _, err := NewPolicySnapshot(data); err == nil {
		t.Fatal("cycle accepted")
	}
	data.Roles[0].ParentID = nil
	data.Grants[0].PermissionID = "missing"
	if _, err := NewPolicySnapshot(data); err == nil {
		t.Fatal("missing permission accepted")
	}
}

func TestPolicySnapshotDepth(t *testing.T) {
	var data PolicyData
	for i := 0; i < MaxRoleDepth; i++ {
		role := Role{ID: fmt.Sprint(i), Scope: ScopeOrg}
		if i > 0 {
			parent := fmt.Sprint(i - 1)
			role.ParentID = &parent
		}
		data.Roles = append(data.Roles, role)
	}
	if _, err := NewPolicySnapshot(data); err != nil {
		t.Fatal("maximum valid depth rejected", err)
	}
	parent := fmt.Sprint(MaxRoleDepth - 1)
	data.Roles = append(data.Roles, Role{ID: "extra", Scope: ScopeOrg, ParentID: &parent})
	if _, err := NewPolicySnapshot(data); err == nil {
		t.Fatal("excess depth accepted")
	}
}
