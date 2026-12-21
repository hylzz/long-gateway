package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/fx"

	"github.com/hylzz/long-gateway/internal/app"
	adminapp "github.com/hylzz/long-gateway/internal/application/admin"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
)

func TestHTTPModuleProvidesHandlersWithDisabledDependencies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	saveConfig(t, path, configBody("allow-all", ""))
	var handler *adminhttp.AuthHandler
	var users *adminhttp.UserHandler
	var roles *adminhttp.RoleHandler
	var menus *adminhttp.MenuHandler
	var apis *adminhttp.APIHandler
	var userService *adminapp.UserService
	var roleService *adminapp.RoleService
	var menuService *adminapp.MenuService
	var catalog *adminapp.PermissionCatalog
	_, server := newApp(t, path, fx.Populate(&handler, &users, &roles, &menus, &apis, &userService, &roleService, &menuService, &catalog))
	if handler == nil || users == nil || roles == nil || menus == nil || apis == nil {
		t.Fatal("HTTP module did not provide all resource handlers")
	}
	if userService == nil || roleService == nil || menuService == nil || catalog == nil {
		t.Fatal("admin module did not provide resource services")
	}
	// 关闭基础设施不等于缺少 handler；已装配的登录入口必须正常返回不可用。
	request := httptest.NewRequest(http.MethodPost, "/admin/v1/auth/login",
		strings.NewReader(`{"username":"operator","password":"password"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("login status = %d, want 503: %s", response.Code, response.Body.String())
	}
}

func configBody(mode, extra string) string {
	return fmt.Sprintf("system:\n  addr: '127.0.0.1:0'\n  use-postgres: false\n  use-redis: false\nzap:\n  level: error\ncors:\n  mode: %s\n%s", mode, extra)
}

func saveConfig(t *testing.T, path, body string) {
	t.Helper()
	// 原子替换避免测试把尚未写完的配置误当成一次成功发布。
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, path); err != nil {
		t.Fatal(err)
	}
}

func newApp(t *testing.T, path string, extra ...fx.Option) (*fx.App, *http.Server) {
	t.Helper()
	var srv *http.Server
	opts := []fx.Option{app.Modules, fx.Supply(path), fx.NopLogger, fx.Populate(&srv)}
	opts = append(opts, extra...)
	a := fx.New(opts...)
	if err := a.Err(); err != nil {
		t.Fatal(err)
	}
	return a, srv
}

func requestStatus(t *testing.T, srv *http.Server, path string) int {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	req, err := http.NewRequest(http.MethodGet, "http://"+srv.Addr+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://console.example.com")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func TestApplicationReloadsCORSAndStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	saveConfig(t, path, configBody("allow-all", ""))
	a, srv := newApp(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = a.Stop(stopCtx)
	})
	if got := requestStatus(t, srv, "/admin/v1/ping"); got != http.StatusOK {
		t.Fatalf("initial status = %d", got)
	}
	saveConfig(t, path, configBody("strict-whitelist", ""))
	deadline := time.Now().Add(3 * time.Second)
	for requestStatus(t, srv, "/admin/v1/ping") != http.StatusForbidden {
		if time.Now().After(deadline) {
			t.Fatal("CORS policy did not reload")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// 解析或校验失败都不得覆盖已生效的严格白名单。
	for _, body := range []string{"cors: [", configBody("typo", "")} {
		saveConfig(t, path, body)
		until := time.Now().Add(100 * time.Millisecond)
		for time.Now().Before(until) {
			if got := requestStatus(t, srv, "/admin/v1/ping"); got != http.StatusForbidden {
				t.Fatalf("invalid reload changed CORS: %d", got)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// 文件恢复合法后仍然能够重载，证明错误没有终止监听。
	saveConfig(t, path, configBody("allow-all", ""))
	deadline = time.Now().Add(3 * time.Second)
	for requestStatus(t, srv, "/admin/v1/ping") != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("watcher did not recover")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := requestStatus(t, srv, "/health"); got != http.StatusOK {
		t.Fatalf("health = %d", got)
	}
	if err := a.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", srv.Addr, 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("HTTP listener remained open after stop")
	}
}

func TestApplicationRejectsOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := strings.Replace(configBody("allow-all", ""), "127.0.0.1:0", listener.Addr().String(), 1)
	saveConfig(t, path, body)
	a, _ := newApp(t, path)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.Start(ctx); err == nil || !strings.Contains(err.Error(), "listen http") {
		t.Fatalf("expected listen failure, got %v", err)
	}
}

func TestWatcherStartupFailureRollsBackHTTP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	saveConfig(t, path, configBody("allow-all", ""))
	a, srv := newApp(t, path)
	// 模拟完成初次读取后，监听目录在启动前被移除。
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := a.Start(ctx); err == nil {
		t.Fatal("application started without a config watcher")
	}
	conn, err := net.DialTimeout("tcp", srv.Addr, 100*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("failed startup did not close HTTP listener")
	}
}

func TestApplicationRequiresEnabledDependencies(t *testing.T) {
	for _, dependency := range []string{"postgres", "redis"} {
		t.Run(dependency, func(t *testing.T) {
			// 保留端口但不执行协议握手，稳定模拟依赖不可用且不依赖本机基础设施。
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			host, port, err := net.SplitHostPort(listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			extra := "redis:\n  addr: '" + listener.Addr().String() + "'\n"
			if dependency == "postgres" {
				extra = fmt.Sprintf("postgres:\n  host: '%s'\n  port: '%s'\n  ssl-mode: disable\n  connect-timeout-ms: 100\n", host, port)
			}
			path := filepath.Join(t.TempDir(), "config.yaml")
			body := strings.Replace(configBody("allow-all", extra), "use-"+dependency+": false", "use-"+dependency+": true", 1)
			saveConfig(t, path, body)
			var pool *pgxpool.Pool
			var redisClient goredis.Cmdable
			// Decorate 只观察其他组件实际请求的依赖；不用 Populate，避免测试本身触发构造而掩盖启动时缺少依赖的问题。
			a, _ := newApp(t, path, fx.Decorate(
				func(p *pgxpool.Pool) *pgxpool.Pool { pool = p; return p },
				func(c goredis.Cmdable) goredis.Cmdable { redisClient = c; return c },
			))
			ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			defer cancel()
			if err := a.Start(ctx); err == nil {
				t.Fatal("application started without a working dependency")
			}
			// 失败的启动钩子不会收到 Fx OnStop，必须自行释放对应资源。
			if pool != nil && pool.Stat().TotalConns() != 0 {
				t.Fatal("postgres pool was not closed")
			}
			if redisClient != nil {
				// Fx 超时可能先于钩子清理完成返回；在有界时间内确认最终释放。
				deadline := time.Now().Add(time.Second)
				for {
					pingCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
					err := redisClient.Ping(pingCtx).Err()
					cancel()
					if errors.Is(err, goredis.ErrClosed) {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("redis client was not closed: %v", err)
					}
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
}
