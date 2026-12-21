package http_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	httpiface "github.com/hylzz/long-gateway/internal/interfaces/http"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
	"go.uber.org/zap"
)

func TestRouterGroupsPreserveRoutesAndAuthentication(t *testing.T) {
	router := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(nil), Config: testConfig(), Logger: zap.NewNop()})
	expected := map[string]int{
		"GET /health":                 http.StatusOK,
		"GET /v1/health":              http.StatusOK,
		"GET /admin/v1/ping":          http.StatusOK,
		"POST /admin/v1/auth/login":   http.StatusServiceUnavailable,
		"POST /admin/v1/auth/logout":  http.StatusUnauthorized,
		"GET /admin/v1/auth/profile":  http.StatusUnauthorized,
		"PUT /admin/v1/auth/password": http.StatusUnauthorized,
	}
	for _, operation := range []domain.Operation{
		domain.ListUsers, domain.GetUser, domain.CreateUser, domain.UpdateUser, domain.DeleteUser,
		domain.ListRoles, domain.GetRole, domain.CreateRole, domain.UpdateRole, domain.DeleteRole,
		domain.GetPermissions, domain.SetPermissions, domain.ListAPIs,
		domain.ListMenus, domain.GetMenu, domain.CreateMenu, domain.UpdateMenu, domain.DeleteMenu,
		domain.GetRoleMenus, domain.SetRoleMenus, domain.CurrentMenus,
	} {
		method, path := operation.Route()
		expected[method+" "+path] = http.StatusUnauthorized
	}
	routes := router.Routes()
	if len(routes) != len(expected) {
		t.Fatalf("route count = %d, want %d", len(routes), len(expected))
	}
	for _, route := range routes {
		key := route.Method + " " + route.Path
		status, ok := expected[key]
		if !ok {
			t.Errorf("unexpected route: %s", key)
			continue
		}
		t.Run(key, func(t *testing.T) {
			path := strings.ReplaceAll(route.Path, ":id", "00000000-0000-4000-8000-000000000001")
			// 登录接口不应要求已有会话；依赖关闭时应调用登录服务并返回 503，其余管理接口拒绝匿名请求。
			req := httptest.NewRequest(route.Method, path, strings.NewReader(`{"username":"operator","password":"password"}`))
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != status {
				t.Fatalf("status = %d, want %d: %s", response.Code, status, response.Body.String())
			}
		})
	}
}
