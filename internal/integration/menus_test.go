package integration_test

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
)

func TestMenusIntegration(t *testing.T) {
	h := newManagementHarness(t)
	create := func(code string, parent *string) domain.Menu {
		return decodeBody[domain.Menu](h.t, h.call(0, "POST", "/admin/v1/menus", map[string]any{"code": code, "title": code, "parent_id": parent, "route": "/system/" + code}, h.rootToken, 201))
	}
	get := func(id string) domain.Menu {
		return decodeBody[domain.Menu](h.t, h.call(1, "GET", "/admin/v1/menus/"+id, nil, h.rootToken, 200))
	}
	grants := func(role string, ids []string) domain.RoleMenusView {
		version := h.role(role).Version
		return decodeBody[domain.RoleMenusView](h.t, h.call(0, "POST", "/admin/v1/roles/"+role+"/menus", map[string]any{"version": version, "menu_ids": ids}, h.rootToken, 200))
	}
	navigation := func(token string) domain.MenuTree {
		return decodeBody[domain.MenuTree](h.t, h.call(1, "GET", "/admin/v1/menus/current", nil, token, 200))
	}
	parent := create("test-parent", nil)
	child := create("test-child", &parent.ID)
	sibling := create("test-sibling", &parent.ID)
	t.Run("CRUD validation graph and optimistic concurrency", func(t *testing.T) {
		h.t = t
		h.call(0, "POST", "/admin/v1/menus", map[string]any{"code": parent.Code, "title": "duplicate"}, h.rootToken, 409)
		h.call(0, "POST", "/admin/v1/menus", map[string]any{"code": "orphan", "title": "orphan", "parent_id": uuid.NewString()}, h.rootToken, 400)
		for _, route := range []string{"//evil.test", "/a/../b", "/a?x=1"} {
			h.call(0, "POST", "/admin/v1/menus", map[string]any{"code": "invalid-route", "title": "invalid", "route": route}, h.rootToken, 400)
		}
		h.call(0, "PATCH", "/admin/v1/menus/"+parent.ID, map[string]any{"version": parent.Version, "parent_id": child.ID}, h.rootToken, 400)
		h.call(0, "DELETE", fmt.Sprintf("/admin/v1/menus/%s?version=%d", parent.ID, parent.Version), nil, h.rootToken, 409)
		h.call(0, "GET", "/admin/v1/menus?page=1", nil, h.rootToken, 400)
		h.call(0, "PATCH", "/admin/v1/menus/"+child.ID, map[string]any{"version": child.Version, "code": "immutable"}, h.rootToken, 400)
		h.call(0, "PATCH", "/admin/v1/menus/"+child.ID, map[string]any{"version": child.Version, "sort_order": 4}, h.rootToken, 200)
		updated := get(child.ID)
		if updated.ParentID == nil || *updated.ParentID != parent.ID || updated.Route == nil {
			t.Fatal("omitted patch fields changed")
		}
		h.call(0, "PATCH", "/admin/v1/menus/"+child.ID, map[string]any{"version": child.Version, "title": "stale"}, h.rootToken, 409)
		h.call(0, "PATCH", "/admin/v1/menus/"+child.ID, map[string]any{"version": updated.Version, "parent_id": nil, "route": nil}, h.rootToken, 200)
		updated = get(child.ID)
		if updated.ParentID != nil || updated.Route != nil {
			t.Fatal("explicit null not applied")
		}
		h.call(0, "PATCH", "/admin/v1/menus/"+child.ID, map[string]any{"version": updated.Version, "parent_id": parent.ID, "route": "/test-child"}, h.rootToken, 200)
		// 两实例使用同一版本竞争，只允许一个更新提交。
		version := get(sibling.ID).Version
		results := make(chan int, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				results <- h.request(i, "PATCH", "/admin/v1/menus/"+sibling.ID, map[string]any{"version": version, "sort_order": i}, h.rootToken).Code
			}(i)
		}
		wg.Wait()
		close(results)
		counts := map[int]int{}
		for code := range results {
			counts[code]++
		}
		if counts[200] != 1 || counts[409] != 1 {
			t.Fatal(counts)
		}
	})
	h.t = t
	role := h.newRole("menu-parent-role", "platform", nil, false)
	h.permissions(role.ID, []string{"00000000-0000-4000-8000-000000000021", "00000000-0000-4000-8000-000000000001"})
	inherited := h.newRole("menu-child-role", "platform", &role.ID, false)
	user, token := h.newUser("menu-user", inherited.ID, nil, nil)
	t.Run("inheritance hidden subtree and independent API grants", func(t *testing.T) {
		h.t = t
		if len(navigation(token).Items) != 0 {
			t.Fatal("custom role unexpectedly seeded")
		}
		before := decodeBody[domain.GrantsView](t, h.call(0, "GET", "/admin/v1/roles/"+role.ID+"/permissions", nil, h.rootToken, 200))
		grants(role.ID, []string{child.ID})
		view := grants(inherited.ID, []string{sibling.ID})
		if len(view.DirectIDs) != 1 || len(view.EffectiveIDs) != 2 {
			t.Fatal(view)
		}
		tree := navigation(token)
		if len(tree.Items) != 1 || !tree.Items[0].ContainerOnly || tree.Items[0].Route != nil || len(tree.Items[0].Children) != 2 {
			t.Fatalf("bad inherited tree %+v", tree)
		}
		p := get(parent.ID)
		h.call(0, "PATCH", "/admin/v1/menus/"+parent.ID, map[string]any{"version": p.Version, "hidden": true}, h.rootToken, 200)
		if len(navigation(token).Items) != 0 {
			t.Fatal("hidden ancestor leaked descendants")
		}
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 200)
		// 授予菜单不等于允许调用菜单管理 API。
		h.call(1, "GET", "/admin/v1/menus", nil, token, 403)
		after := decodeBody[domain.GrantsView](t, h.call(0, "GET", "/admin/v1/roles/"+role.ID+"/permissions", nil, h.rootToken, 200))
		if !reflect.DeepEqual(before.DirectIDs, after.DirectIDs) {
			t.Fatal("menu update changed API permissions")
		}
		p = get(parent.ID)
		h.call(0, "PATCH", "/admin/v1/menus/"+parent.ID, map[string]any{"version": p.Version, "hidden": false}, h.rootToken, 200)
		oldVersion := h.role(inherited.ID).Version
		grants(inherited.ID, []string{})
		h.call(0, "POST", "/admin/v1/roles/"+inherited.ID+"/menus", map[string]any{"version": oldVersion, "menu_ids": []string{sibling.ID}}, h.rootToken, 409)
		if len(navigation(token).Items[0].Children) != 1 {
			t.Fatal("direct grant removal failed")
		}
		h.call(0, "POST", "/admin/v1/roles/"+role.ID+"/menus", map[string]any{"version": h.role(role.ID).Version, "menu_ids": nil}, h.rootToken, 400)
		for _, ids := range [][]string{{child.ID, child.ID}, {uuid.NewString()}} {
			h.call(0, "POST", "/admin/v1/roles/"+role.ID+"/menus", map[string]any{"version": h.role(role.ID).Version, "menu_ids": ids}, h.rootToken, 400)
		}
	})
	t.Run("deletion invalidates affected role version", func(t *testing.T) {
		h.t = t
		leaf := create("delete-menu", nil)
		grants(inherited.ID, []string{leaf.ID})
		old := h.role(inherited.ID).Version
		h.call(0, "DELETE", fmt.Sprintf("/admin/v1/menus/%s?version=%d", leaf.ID, leaf.Version), nil, h.rootToken, 204)
		h.call(1, "GET", "/admin/v1/menus/"+leaf.ID, nil, h.rootToken, 404)
		h.call(0, "POST", "/admin/v1/roles/"+inherited.ID+"/menus", map[string]any{"version": old, "menu_ids": []string{}}, h.rootToken, 409)
		view := decodeBody[domain.RoleMenusView](t, h.call(0, "GET", "/admin/v1/roles/"+inherited.ID+"/menus", nil, h.rootToken, 200))
		if len(view.DirectIDs) != 0 || len(view.EffectiveIDs) != 1 {
			t.Fatal(view)
		}
	})
	t.Run("audit rollback and corrupt graph fail closed", func(t *testing.T) {
		h.t = t
		p := get(parent.ID)
		var version int64
		if err := h.pool.QueryRow(h.ctx, "SELECT auth_version FROM meta.config_revision WHERE id=1").Scan(&version); err != nil {
			t.Fatal(err)
		}
		h.exec("ALTER TABLE audit.admin_events ADD CONSTRAINT menu_reject CHECK (action <> 'menus.update') NOT VALID")
		h.call(0, "PATCH", "/admin/v1/menus/"+p.ID, map[string]any{"version": p.Version, "title": "rollback"}, h.rootToken, 503)
		h.exec("ALTER TABLE audit.admin_events DROP CONSTRAINT menu_reject")
		if get(p.ID).Title != p.Title || get(p.ID).Version != p.Version {
			t.Fatal("audit failure committed menu")
		}
		var after int64
		if err := h.pool.QueryRow(h.ctx, "SELECT auth_version FROM meta.config_revision WHERE id=1").Scan(&after); err != nil {
			t.Fatal(err)
		}
		if version != after {
			t.Fatal("audit failure advanced authorization version")
		}
		h.exec("UPDATE auth.menus SET parent_id=$2 WHERE id=$1", parent.ID, child.ID)
		h.call(1, "GET", "/admin/v1/menus/current", nil, token, 503)
		h.exec("UPDATE auth.menus SET parent_id=NULL WHERE id=$1", parent.ID)
		h.call(1, "GET", "/admin/v1/menus/current", nil, token, 200)
	})
	t.Run("seed idempotence and builtin menu edits", func(t *testing.T) {
		h.t = t
		tree := navigation(h.rootToken)
		if len(tree.Items) != 1 || len(tree.Items[0].Children) != 3 {
			t.Fatalf("unexpected default tree %+v", tree)
		}
		root := tree.Items[0]
		h.call(0, "PATCH", "/admin/v1/menus/"+root.ID, map[string]any{"version": root.Version, "title": "edited default"}, h.rootToken, 200)
		grants(h.root.RoleID, []string{})
		deleted := get(root.Children[2].ID)
		h.call(0, "DELETE", fmt.Sprintf("/admin/v1/menus/%s?version=%d", deleted.ID, deleted.Version), nil, h.rootToken, 204)
		if err := postgres.Migrate(h.ctx, h.pool); err != nil {
			t.Fatal(err)
		}
		if get(root.ID).Title != "edited default" || len(navigation(h.rootToken).Items) != 0 {
			t.Fatal("migration overwrote manual edits")
		}
		h.call(1, "GET", "/admin/v1/menus/"+deleted.ID, nil, h.rootToken, 404)
		grants(h.root.RoleID, []string{root.ID})
	})
	t.Run("upgrade preserves recoverable administrator", func(t *testing.T) {
		h.t = t
		raw, err := os.ReadFile("../infrastructure/persistence/postgres/migrations/0004_admin_menus.sql")
		if err != nil {
			t.Fatal(err)
		}
		custom := h.newRole("upgrade-old-admin", "platform", nil, false)
		for _, reject := range []bool{false, true} {
			func() {
				tx, err := h.pool.Begin(h.ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = tx.Rollback(h.ctx) }()
				_, err = tx.Exec(h.ctx, `DROP TABLE auth.role_menus; DROP TABLE auth.menus;
     DELETE FROM auth.role_permissions WHERE permission_id >= '00000000-0000-4000-8000-000000000014'::uuid;
     DELETE FROM auth.api_permissions WHERE id >= '00000000-0000-4000-8000-000000000014'::uuid;`)
				if err != nil {
					t.Fatal(err)
				}
				if reject {
					if _, err = tx.Exec(h.ctx, `INSERT INTO auth.role_permissions(role_id,permission_id) SELECT $1,id FROM auth.api_permissions`, custom.ID); err != nil {
						t.Fatal(err)
					}
					if _, err = tx.Exec(h.ctx, `UPDATE auth.admin_users SET role_id=$1 WHERE role_scope='platform'`, custom.ID); err != nil {
						t.Fatal(err)
					}
				}
				_, err = tx.Exec(h.ctx, string(raw))
				if reject {
					if err == nil || !strings.Contains(err.Error(), "requires an active full platform administrator") {
						t.Fatalf("unsafe migration not rejected: %v", err)
					}
				} else if err != nil {
					t.Fatalf("valid upgrade failed: %v", err)
				}
			}()
		}
	})
	t.Run("scope boundaries app read and disabled sessions", func(t *testing.T) {
		h.t = t
		tenant, org := uuid.NewString(), uuid.NewString()
		h.exec("INSERT INTO meta.tenants(id,name,slug) VALUES($1,'Menus','menus')", tenant)
		h.exec("INSERT INTO meta.orgs(id,tenant_id,name,slug) VALUES($1,$2,'Menus','menus')", org, tenant)
		orgRole := h.newRole("menu-org-role", "org", nil, true)
		h.permissions(orgRole.ID, []string{"00000000-0000-4000-8000-000000000016", "00000000-0000-4000-8000-000000000020", "00000000-0000-4000-8000-000000000019", "00000000-0000-4000-8000-000000000021"})
		_, orgToken := h.newUser("menu-org-user", orgRole.ID, &tenant, &org)
		h.call(0, "POST", "/admin/v1/menus", map[string]any{"code": "org-created", "title": "no"}, orgToken, 403)
		h.call(0, "POST", "/admin/v1/roles/"+orgRole.ID+"/menus", map[string]any{"version": h.role(orgRole.ID).Version, "menu_ids": []string{child.ID}}, orgToken, 403)
		h.call(0, "GET", "/admin/v1/roles/"+role.ID+"/menus", nil, orgToken, 404)
		h.call(0, "GET", "/admin/v1/roles/"+orgRole.ID+"/menus", nil, orgToken, 200)
		appRole := "00000000-0000-4000-9000-000000000004"
		grants(appRole, []string{child.ID})
		_, appToken := h.newUser("menu-app-user", appRole, &tenant, &org)
		if len(navigation(appToken).Items) != 1 {
			t.Fatal("app current menu rejected")
		}
		h.call(0, "GET", "/admin/v1/menus", nil, appToken, 403)
		// 即使存在菜单授权，也必须另行授予当前导航 API 权限。
		noAPI := h.newRole("menu-without-api", "platform", nil, false)
		grants(noAPI.ID, []string{child.ID})
		_, noAPIToken := h.newUser("menu-no-api-user", noAPI.ID, nil, nil)
		h.call(0, "GET", "/admin/v1/menus/current", nil, noAPIToken, 403)
		h.call(0, "PATCH", "/admin/v1/admin-users/"+user.ID, map[string]any{"version": h.user(user.ID).Version, "status": "disabled"}, h.rootToken, 200)
		h.call(1, "GET", "/admin/v1/menus/current", nil, token, 401)
	})
}
