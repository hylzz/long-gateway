package auth

import (
	"fmt"
	"sync"
	"testing"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

func TestPolicyInheritanceIsScopedExactAndConcurrent(t *testing.T) {
	parent := "parent"
	data := domain.PolicyData{Version: 1, Roles: []domain.Role{{ID: parent, Scope: "org"}, {ID: "child", Scope: "org", ParentID: &parent}},
		Permissions: []domain.Permission{{ID: "read", Path: "/admin/v1/admin-users/:id", Method: "GET"}}, Grants: []domain.RolePermission{{RoleID: parent, PermissionID: "read"}}}
	policy, err := NewPolicy(data)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			allowed, err := policy.Allows("child", "GET", "/admin/v1/admin-users/:id")
			if err != nil || !allowed {
				t.Error("inherited permission denied", err)
			}
		}()
	}
	wg.Wait()
	for _, path := range []string{"/admin/v1/admin-users/actual-id", "/admin/v1/admin-users/:id/extra"} {
		if allowed, err := policy.Allows("child", "GET", path); err != nil || allowed {
			t.Fatal("non-template path allowed", err)
		}
	}
	if allowed, _ := policy.Allows("child", "POST", "/admin/v1/admin-users/:id"); allowed {
		t.Fatal("wrong method allowed")
	}
	ids := policy.PermissionIDs("child")
	ids[0] = "changed"
	if policy.PermissionIDs("child")[0] != "read" {
		t.Fatal("exposed mutable policy state")
	}
	// 构建后修改来源快照不改变已发布的权限。
	data.Roles[0].Scope = "platform"
	data.Grants = nil
	if allowed, _ := policy.Allows("child", "GET", "/admin/v1/admin-users/:id"); !allowed {
		t.Fatal("input mutation changed policy")
	}
}

func TestPolicyInheritanceDepthBound(t *testing.T) {
	data := domain.PolicyData{Version: 1, Permissions: []domain.Permission{{ID: "read", Path: "/read", Method: "GET"}},
		Grants: []domain.RolePermission{{RoleID: "role-0", PermissionID: "read"}}}
	for i := 0; i < domain.MaxRoleDepth; i++ {
		role := domain.Role{ID: fmt.Sprintf("role-%d", i), Scope: "org"}
		if i > 0 {
			parent := fmt.Sprintf("role-%d", i-1)
			role.ParentID = &parent
		}
		data.Roles = append(data.Roles, role)
	}
	policy, err := NewPolicy(data)
	if err != nil {
		t.Fatal(err)
	}
	last := fmt.Sprintf("role-%d", domain.MaxRoleDepth-1)
	if allowed, err := policy.Allows(last, "GET", "/read"); err != nil || !allowed {
		t.Fatal("maximum supported inheritance denied", err)
	}
	data.Roles = append(data.Roles, domain.Role{ID: "too-deep", Scope: "org", ParentID: &last})
	if _, err := NewPolicy(data); err == nil {
		t.Fatal("excessive inheritance accepted")
	}
}

func TestPolicyRejectsInvalidGraph(t *testing.T) {
	a, b := "a", "b"
	for _, roles := range [][]domain.Role{
		{{ID: a, Scope: "org", ParentID: &b}, {ID: b, Scope: "org", ParentID: &a}},
		{{ID: a, Scope: "org", ParentID: &b}, {ID: b, Scope: "platform"}},
		{{ID: a, Scope: "org", ParentID: &b}},
	} {
		if _, err := NewPolicy(domain.PolicyData{Version: 1, Roles: roles}); err == nil {
			t.Fatal("invalid graph accepted")
		}
	}
}
