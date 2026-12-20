package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hylzz/long-gateway/config"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/auth"
	cache "github.com/hylzz/long-gateway/internal/infrastructure/cache/redis"
	"github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
	httpiface "github.com/hylzz/long-gateway/internal/interfaces/http"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// managementHarness 的所有 SQL 仅运行在显式指定的可销毁测试库；会话只清理本次随机 sid。
type managementHarness struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	routers   [2]*gin.Engine
	tokens    *auth.Tokens
	sessions  *cache.AdminSessions
	rootToken string
	root      domain.ManagedUser
}

const startingPassword = "integration starting password"
const changedPassword = "integration changed password"

func newManagementHarness(t *testing.T) *managementHarness {
	t.Helper()
	dsn, addr := os.Getenv("LGW_TEST_POSTGRES_DSN"), os.Getenv("LGW_TEST_REDIS_ADDR")
	if dsn == "" || addr == "" {
		t.Skip("set LGW_TEST_POSTGRES_DSN and LGW_TEST_REDIS_ADDR for real infrastructure tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if !strings.HasPrefix(pool.Config().ConnConfig.Database, "lgw_test_") {
		t.Fatal("refusing non-test database")
	}
	client := goredis.NewClient(&goredis.Options{Addr: addr, Password: os.Getenv("LGW_TEST_REDIS_PASSWORD"), ContextTimeoutEnabled: true})
	t.Cleanup(func() { _ = client.Close() })
	h := &managementHarness{t: t, ctx: ctx, pool: pool, sessions: cache.NewAdminSessions(client)}
	h.exec("DROP SCHEMA IF EXISTS auth CASCADE; DROP SCHEMA IF EXISTS meta CASCADE; DROP SCHEMA IF EXISTS audit CASCADE; DROP TABLE IF EXISTS public.schema_migrations")
	if err = postgres.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = bootstrapAdmin(ctx, pool, "rbac-admin", startingPassword); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Server{JWT: config.JWT{SigningKey: strings.Repeat("k", 32), Issuer: "management-integration", ExpiresTime: "30m", SessionTime: "12h"}}
	tokens, ttl, sessionTTL, err := auth.NewTokens(cfg.JWT)
	if err != nil {
		t.Fatal(err)
	}
	h.tokens = tokens
	for i := range h.routers {
		passwords, err := auth.NewPasswords()
		if err != nil {
			t.Fatal(err)
		}
		svc := application.NewAuthService(postgres.NewAdminRepository(pool), h.sessions, tokens, passwords, ttl, sessionTTL, 5*time.Minute)
		executor := application.NewAuthorizationExecutor(postgres.NewAuthorizationRepository(pool), auth.NewPolicy)
		h.routers[i] = httpiface.NewRouter(httpiface.RouterParams{AuthHandler: adminhttp.NewAuthHandler(svc), Config: cfg, Logger: zap.NewNop(), Admin: svc, UserHandler: adminhttp.NewUserHandler(application.NewUserService(executor, passwords)), RoleHandler: adminhttp.NewRoleHandler(application.NewRoleService(executor)), MenuHandler: adminhttp.NewMenuHandler(application.NewMenuService(executor)), APIHandler: adminhttp.NewAPIHandler(application.NewPermissionCatalog(executor))})
	}
	initial := h.login("rbac-admin", startingPassword)
	h.call(0, "GET", "/admin/v1/admin-users", nil, initial, 403)
	h.call(0, "PUT", "/admin/v1/auth/password", map[string]any{"old_password": startingPassword, "new_password": changedPassword}, initial, 204)
	h.rootToken = h.login("rbac-admin", changedPassword)
	profile := decodeBody[domain.Identity](t, h.call(0, "GET", "/admin/v1/auth/profile", nil, h.rootToken, 200))
	h.root = h.user(profile.ID)
	return h
}
func (h *managementHarness) exec(query string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(h.ctx, query, args...); err != nil {
		h.t.Fatal(err)
	}
}
func (h *managementHarness) request(instance int, method, path string, body any, token string) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.routers[instance].ServeHTTP(w, req)
	return w
}
func (h *managementHarness) call(instance int, method, path string, body any, token string, status int) *httptest.ResponseRecorder {
	h.t.Helper()
	w := h.request(instance, method, path, body, token)
	if w.Code != status {
		h.t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w
}
func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}
func (h *managementHarness) login(username, password string) string {
	h.t.Helper()
	result := decodeBody[struct {
		Token string `json:"token"`
	}](h.t, h.call(0, "POST", "/admin/v1/auth/login", map[string]any{"username": username, "password": password}, "", 200))
	claims, err := h.tokens.Parse(result.Token)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = h.sessions.Delete(context.Background(), claims.UserID, claims.SID) })
	return result.Token
}
func (h *managementHarness) user(id string) domain.ManagedUser {
	return decodeBody[domain.ManagedUser](h.t, h.call(0, "GET", "/admin/v1/admin-users/"+id, nil, h.rootToken, 200))
}
func (h *managementHarness) role(id string) domain.Role {
	return decodeBody[domain.Role](h.t, h.call(0, "GET", "/admin/v1/roles/"+id, nil, h.rootToken, 200))
}
func (h *managementHarness) newRole(code, scope string, parent *string, delegatable bool) domain.Role {
	return decodeBody[domain.Role](h.t, h.call(0, "POST", "/admin/v1/roles", map[string]any{"code": code, "name": code, "scope": scope, "parent_id": parent, "delegatable": delegatable}, h.rootToken, 201))
}
func (h *managementHarness) permissions(roleID string, ids []string) domain.GrantsView {
	role := h.role(roleID)
	return decodeBody[domain.GrantsView](h.t, h.call(0, "POST", "/admin/v1/roles/"+roleID+"/permissions", map[string]any{"version": role.Version, "permission_ids": ids}, h.rootToken, 200))
}
func (h *managementHarness) newUser(name, roleID string, tenant, org *string) (domain.ManagedUser, string) {
	h.t.Helper()
	user := decodeBody[domain.ManagedUser](h.t, h.call(0, "POST", "/admin/v1/admin-users", map[string]any{"username": name, "password": startingPassword, "role_id": roleID, "tenant_id": tenant, "org_id": org}, h.rootToken, 201))
	token := h.login(name, startingPassword)
	h.call(0, "PUT", "/admin/v1/auth/password", map[string]any{"old_password": startingPassword, "new_password": changedPassword}, token, 204)
	return h.user(user.ID), h.login(name, changedPassword)
}

func TestManagementIntegration(t *testing.T) {
	h := newManagementHarness(t)
	t.Run("catalog inputs builtin and optimistic versions", func(t *testing.T) {
		h.t = t
		h.call(0, "GET", "/admin/v1/admin-users", nil, "", 401)
		catalog := decodeBody[domain.PageResult[domain.Permission]](t, h.call(0, "GET", "/admin/v1/apis?page_size=100", nil, h.rootToken, 200))
		if catalog.Total != 21 {
			t.Fatal("incorrect API directory", catalog.Total)
		}
		for _, p := range catalog.Items {
			found := false
			for _, route := range h.routers[0].Routes() {
				if route.Path == p.Path && route.Method == p.Method {
					found = true
				}
			}
			if !found {
				t.Fatal("catalog route not registered", p)
			}
		}
		h.call(0, "GET", "/admin/v1/admin-users?page_size=101", nil, h.rootToken, 400)
		h.call(0, "GET", "/admin/v1/admin-users?unknown=yes", nil, h.rootToken, 400)
		h.call(0, "GET", "/admin/v1/admin-users/not-uuid", nil, h.rootToken, 400)
		h.call(0, "POST", "/admin/v1/roles", map[string]any{"code": "bad-role", "scope": "platform", "name": "bad", "delegatable": true}, h.rootToken, 400)
		h.call(0, "POST", "/admin/v1/admin-users", map[string]any{"username": "bad-user", "password": startingPassword, "role_id": h.root.RoleID, "nickname": "ok", "tenant_id": nil, "org_id": nil, "status": "active"}, h.rootToken, 400)
		builtin := h.role(h.root.RoleID)
		h.call(0, "DELETE", fmt.Sprintf("/admin/v1/roles/%s?version=%d", builtin.ID, builtin.Version), nil, h.rootToken, 409)
		h.call(0, "POST", "/admin/v1/roles/"+builtin.ID+"/permissions", map[string]any{"version": builtin.Version, "permission_ids": []string{}}, h.rootToken, 409)
		role := h.newRole("editable-role", "org", nil, true)
		h.call(0, "PATCH", "/admin/v1/roles/"+role.ID, map[string]any{"version": role.Version, "name": "updated"}, h.rootToken, 200)
		h.call(0, "PATCH", "/admin/v1/roles/"+role.ID, map[string]any{"version": role.Version, "name": "stale"}, h.rootToken, 409)
		h.call(0, "POST", "/admin/v1/roles", map[string]any{"code": "editable-role", "name": "duplicate", "scope": "org"}, h.rootToken, 409)
	})
	tenant, otherTenant, org, child, sibling, otherOrg := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	h.exec("INSERT INTO meta.tenants(id,name,slug) VALUES($1,'RBAC One','rbac-one'),($2,'RBAC Two','rbac-two')", tenant, otherTenant)
	h.exec("INSERT INTO meta.orgs(id,tenant_id,name,slug) VALUES($1,$2,'RBAC A','rbac-a'),($3,$2,'RBAC C','rbac-c'),($4,$5,'RBAC Other','rbac-other')", org, tenant, sibling, otherOrg, otherTenant)
	h.exec("INSERT INTO meta.orgs(id,tenant_id,parent_id,name,slug) VALUES($1,$2,$3,'RBAC B','rbac-b')", child, tenant, org)
	tenantRole := "00000000-0000-4000-9000-000000000002"
	orgRole := "00000000-0000-4000-9000-000000000003"
	tenantUser, tenantToken := h.newUser("tenant-admin", tenantRole, &tenant, &org)
	orgUser, orgToken := h.newUser("org-admin", orgRole, &tenant, &org)
	childUser, childToken := h.newUser("child-admin", orgRole, &tenant, &child)
	siblingUser, _ := h.newUser("sibling-admin", orgRole, &tenant, &sibling)
	otherUser, _ := h.newUser("other-admin", orgRole, &otherTenant, &otherOrg)
	_ = tenantUser
	t.Run("tenant and subtree delegation", func(t *testing.T) {
		h.t = t
		list := decodeBody[domain.PageResult[domain.ManagedUser]](t, h.call(0, "GET", "/admin/v1/admin-users", nil, orgToken, 200))
		if list.Total != 3 {
			t.Fatal("unexpected subtree", list.Total)
		}
		for _, user := range list.Items {
			if user.ID == siblingUser.ID || user.ID == otherUser.ID || user.TenantID == nil || *user.TenantID != tenant {
				t.Fatal("scope leak")
			}
		}
		tenantList := decodeBody[domain.PageResult[domain.ManagedUser]](t, h.call(1, "GET", "/admin/v1/admin-users", nil, tenantToken, 200))
		if tenantList.Total != 4 {
			t.Fatal("tenant scope incomplete", tenantList.Total)
		}
		h.call(0, "GET", "/admin/v1/admin-users/"+childUser.ID, nil, orgToken, 200)
		h.call(0, "GET", "/admin/v1/admin-users/"+siblingUser.ID, nil, orgToken, 404)
		h.call(0, "GET", "/admin/v1/admin-users/"+orgUser.ID, nil, childToken, 404)
		h.call(0, "GET", "/admin/v1/admin-users/"+otherUser.ID, nil, tenantToken, 404)
		h.call(1, "GET", "/admin/v1/admin-users/"+siblingUser.ID, nil, tenantToken, 200)
		h.call(0, "GET", "/admin/v1/admin-users?org_id="+sibling, nil, orgToken, 403)
		h.call(0, "GET", "/admin/v1/admin-users?tenant_id="+otherTenant, nil, tenantToken, 403)
		body := map[string]any{"username": "delegated-user", "password": startingPassword, "role_id": orgRole, "tenant_id": tenant, "org_id": child}
		h.call(0, "POST", "/admin/v1/admin-users", body, orgToken, 201)
		body["username"], body["org_id"] = "outside-user", sibling
		h.call(0, "POST", "/admin/v1/admin-users", body, orgToken, 403)
		body["username"], body["org_id"], body["role_id"] = "elevated-user", child, tenantRole
		h.call(0, "POST", "/admin/v1/admin-users", body, orgToken, 403)
		h.call(0, "POST", "/admin/v1/roles", map[string]any{"code": "forbidden-role", "name": "no", "scope": "org"}, orgToken, 403)
		narrow := h.newRole("narrow-role", "org", nil, true)
		h.permissions(narrow.ID, []string{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000003"})
		_, narrowToken := h.newUser("narrow-user", narrow.ID, &tenant, &org)
		body["username"], body["role_id"] = "broad-grant-user", orgRole
		h.call(0, "POST", "/admin/v1/admin-users", body, narrowToken, 403)
		noDelegate := h.newRole("not-delegatable", "org", nil, false)
		body["username"], body["role_id"] = "not-delegated", noDelegate.ID
		h.call(0, "POST", "/admin/v1/admin-users", body, orgToken, 403)
	})
	t.Run("role inheritance current snapshots and rollback", func(t *testing.T) {
		h.t = t
		parent := h.newRole("parent-role", "org", nil, true)
		readID := "00000000-0000-4000-8000-000000000001"
		h.permissions(parent.ID, []string{readID})
		childRole := h.newRole("child-role", "org", &parent.ID, true)
		_, token := h.newUser("inherited-user", childRole.ID, &tenant, &org)
		h.call(0, "GET", "/admin/v1/admin-users", nil, token, 200)
		grants := decodeBody[domain.GrantsView](t, h.call(0, "GET", "/admin/v1/roles/"+childRole.ID+"/permissions", nil, h.rootToken, 200))
		if len(grants.DirectIDs) != 0 || len(grants.EffectiveIDs) != 1 || grants.EffectiveIDs[0] != readID {
			t.Fatal("inheritance not represented", grants)
		}
		h.permissions(parent.ID, []string{})
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 403)
		h.permissions(parent.ID, []string{readID})
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 200)
		current := h.role(parent.ID)
		h.exec("ALTER TABLE audit.admin_events ADD CONSTRAINT reject_role_grant CHECK(action <> 'roles.permissions.set') NOT VALID")
		h.call(0, "POST", "/admin/v1/roles/"+parent.ID+"/permissions", map[string]any{"version": current.Version, "permission_ids": []string{}}, h.rootToken, 503)
		h.exec("ALTER TABLE audit.admin_events DROP CONSTRAINT reject_role_grant")
		if h.role(parent.ID).Version != current.Version {
			t.Fatal("failed audit advanced version")
		}
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 200)
		h.call(0, "PATCH", "/admin/v1/roles/"+parent.ID, map[string]any{"version": current.Version, "parent_id": childRole.ID}, h.rootToken, 400)
		h.call(0, "PATCH", "/admin/v1/roles/"+parent.ID, map[string]any{"version": current.Version, "parent_id": h.root.RoleID}, h.rootToken, 400)
		h.call(0, "DELETE", fmt.Sprintf("/admin/v1/roles/%s?version=%d", parent.ID, current.Version), nil, h.rootToken, 409)
		h.call(0, "DELETE", fmt.Sprintf("/admin/v1/roles/%s?version=%d", childRole.ID, childRole.Version), nil, h.rootToken, 409)
		h.exec("ALTER TABLE auth.role_permissions RENAME TO role_permissions_unavailable")
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 503)
		h.exec("ALTER TABLE auth.role_permissions_unavailable RENAME TO role_permissions")
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 200)
	})
	t.Run("account updates invalidate existing sessions", func(t *testing.T) {
		h.t = t
		user, token := h.newUser("lifecycle-user", orgRole, &tenant, &org)
		path := "/admin/v1/admin-users/" + user.ID
		updated := decodeBody[domain.ManagedUser](t, h.call(0, "PATCH", path, map[string]any{"version": user.Version, "nickname": "updated"}, h.rootToken, 200))
		h.call(0, "PATCH", path, map[string]any{"version": user.Version, "nickname": "stale"}, h.rootToken, 409)
		disabled := decodeBody[domain.ManagedUser](t, h.call(0, "PATCH", path, map[string]any{"version": updated.Version, "status": "disabled"}, h.rootToken, 200))
		h.call(1, "GET", "/admin/v1/auth/profile", nil, token, 401)
		enabled := decodeBody[domain.ManagedUser](t, h.call(0, "PATCH", path, map[string]any{"version": disabled.Version, "status": "active"}, h.rootToken, 200))
		h.call(1, "GET", "/admin/v1/auth/profile", nil, token, 401)
		token = h.login(user.Username, changedPassword)
		empty := h.newRole("empty-role", "org", nil, true)
		changed := decodeBody[domain.ManagedUser](t, h.call(0, "PATCH", path, map[string]any{"version": enabled.Version, "role_id": empty.ID}, h.rootToken, 200))
		h.call(1, "GET", "/admin/v1/auth/profile", nil, token, 401)
		token = h.login(user.Username, changedPassword)
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 403)
		h.call(0, "PATCH", path, map[string]any{"version": changed.Version, "tenant_id": otherTenant}, h.rootToken, 400)
		h.call(0, "DELETE", fmt.Sprintf("%s?version=%d", path, changed.Version), nil, h.rootToken, 204)
		h.call(1, "GET", "/admin/v1/auth/profile", nil, token, 401)
		h.call(0, "GET", path, nil, h.rootToken, 404)
		h.call(0, "POST", "/admin/v1/admin-users", map[string]any{"username": user.Username, "password": startingPassword, "role_id": orgRole, "tenant_id": tenant, "org_id": org}, h.rootToken, 409)
		h.call(0, "POST", "/admin/v1/auth/login", map[string]any{"username": user.Username, "password": changedPassword}, "", 401)
	})
	t.Run("limited platform cannot escalate and app cannot manage accounts", func(t *testing.T) {
		h.t = t
		limited := h.newRole("limited-platform", "platform", nil, false)
		setID := "00000000-0000-4000-8000-000000000012"
		readID := "00000000-0000-4000-8000-000000000001"
		h.permissions(limited.ID, []string{setID})
		user, token := h.newUser("limited-platform-user", limited.ID, nil, nil)
		limited = h.role(limited.ID)
		h.call(0, "POST", "/admin/v1/roles/"+limited.ID+"/permissions",
			map[string]any{"version": limited.Version, "permission_ids": []string{setID, readID}}, token, 403)
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 403)
		// 普通平台 scope 不是“完整平台管理员”，不能作为最后管理员保护的替代者。
		h.call(0, "GET", "/admin/v1/auth/profile", nil, token, 200)
		if user.Scope != domain.ScopePlatform {
			t.Fatal("invalid limited platform fixture")
		}
		appRole := h.newRole("app-with-account-grant", "app", nil, true)
		h.permissions(appRole.ID, []string{readID})
		_, appToken := h.newUser("app-account", appRole.ID, &tenant, &org)
		h.call(1, "GET", "/admin/v1/admin-users", nil, appToken, 403)
	})
	t.Run("force password change invalidates tokens", func(t *testing.T) {
		h.t = t
		user, token := h.newUser("force-password-user", orgRole, &tenant, &org)
		h.call(0, "PATCH", "/admin/v1/admin-users/"+user.ID,
			map[string]any{"version": user.Version, "must_change_password": true}, h.rootToken, 200)
		h.call(1, "GET", "/admin/v1/auth/profile", nil, token, 401)
		fresh := h.login(user.Username, changedPassword)
		h.call(1, "GET", "/admin/v1/auth/profile", nil, fresh, 200)
		h.call(1, "GET", "/admin/v1/admin-users", nil, fresh, 403)
	})
	t.Run("corrupt role and department graphs fail closed", func(t *testing.T) {
		h.t = t
		first := h.newRole("cycle-first", "org", nil, true)
		second := h.newRole("cycle-second", "org", &first.ID, true)
		h.exec("UPDATE auth.roles SET parent_id=$2 WHERE id=$1", first.ID, second.ID)
		h.call(0, "GET", "/admin/v1/admin-users", nil, h.rootToken, 503)
		h.exec("UPDATE auth.roles SET parent_id=NULL WHERE id=$1", first.ID)
		h.call(0, "GET", "/admin/v1/admin-users", nil, h.rootToken, 200)
		_, token := h.newUser("cycle-org-user", orgRole, &tenant, &org)
		h.exec("UPDATE meta.orgs SET parent_id=$2 WHERE id=$1", org, child)
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 503)
		h.exec("UPDATE meta.orgs SET parent_id=NULL WHERE id=$1", org)
		h.call(1, "GET", "/admin/v1/admin-users", nil, token, 200)
	})
	t.Run("last platform administrator is serialized and inherited", func(t *testing.T) {
		h.t = t
		second, secondToken := h.newUser("platform-second", h.root.RoleID, nil, nil)
		first := h.user(h.root.ID)
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		var wg sync.WaitGroup
		for i, input := range []struct {
			user  domain.ManagedUser
			token string
		}{{first, h.rootToken}, {second, secondToken}} {
			wg.Add(1)
			go func(i int, input struct {
				user  domain.ManagedUser
				token string
			}) {
				defer wg.Done()
				<-start
				results <- h.request(i, "PATCH", "/admin/v1/admin-users/"+input.user.ID, map[string]any{"version": input.user.Version, "status": "disabled"}, input.token)
			}(i, input)
		}
		close(start)
		wg.Wait()
		close(results)
		statuses := map[int]int{}
		for result := range results {
			statuses[result.Code]++
		}
		if statuses[200] != 1 || statuses[409] != 1 {
			t.Fatal("lost last-admin protection", statuses)
		}
		var username, id string
		if err := h.pool.QueryRow(h.ctx, "SELECT username,id::text FROM auth.admin_users WHERE role_scope='platform' AND role_id=$1 AND status='active' AND deleted_at IS NULL", h.root.RoleID).Scan(&username, &id); err != nil {
			t.Fatal(err)
		}
		h.rootToken = h.login(username, changedPassword)
		h.root = h.user(id)
		catalog := decodeBody[domain.PageResult[domain.Permission]](t, h.call(0, "GET", "/admin/v1/apis?page_size=100", nil, h.rootToken, 200))
		ids := make([]string, 0, len(catalog.Items))
		for _, p := range catalog.Items {
			ids = append(ids, p.ID)
		}
		full := h.newRole("full-parent", "platform", nil, false)
		h.permissions(full.ID, ids)
		inherited := h.newRole("full-child", "platform", &full.ID, false)
		current := h.user(id)
		h.call(0, "PATCH", "/admin/v1/admin-users/"+id, map[string]any{"version": current.Version, "role_id": inherited.ID}, h.rootToken, 200)
		h.rootToken = h.login(username, changedPassword)
		full = h.role(full.ID)
		h.call(0, "POST", "/admin/v1/roles/"+full.ID+"/permissions", map[string]any{"version": full.Version, "permission_ids": []string{}}, h.rootToken, 409)
		inherited = h.role(inherited.ID)
		h.call(1, "PATCH", "/admin/v1/roles/"+inherited.ID, map[string]any{"version": inherited.Version, "parent_id": nil}, h.rootToken, 409)
		h.call(1, "GET", "/admin/v1/apis", nil, h.rootToken, 200)
		var unsafeEvents int
		if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM audit.admin_events WHERE before_safe::text LIKE '%password_hash%' OR after_safe::text LIKE '%password_hash%'`).Scan(&unsafeEvents); err != nil || unsafeEvents != 0 {
			t.Fatal("unsafe management audit", unsafeEvents, err)
		}
	})
}
