package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
	"github.com/hylzz/long-gateway/internal/app"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/auth"
	cache "github.com/hylzz/long-gateway/internal/infrastructure/cache/redis"
	"github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
	httpiface "github.com/hylzz/long-gateway/internal/interfaces/http"
)

// TestAdminIntegration 只允许显式指定的独立测试库，Redis 只清理本测试创建的随机会话键。
func TestAdminIntegration(t *testing.T) {
	dsn, redisAddr := os.Getenv("LGW_TEST_POSTGRES_DSN"), os.Getenv("LGW_TEST_REDIS_ADDR")
	if dsn == "" || redisAddr == "" {
		t.Skip("set LGW_TEST_POSTGRES_DSN and LGW_TEST_REDIS_ADDR for real infrastructure tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if !strings.HasPrefix(pool.Config().ConnConfig.Database, "lgw_test_") {
		t.Fatal("refusing to modify a database without lgw_test_ prefix")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, "DROP SCHEMA IF EXISTS auth CASCADE; DROP SCHEMA IF EXISTS meta CASCADE; DROP TABLE IF EXISTS public.schema_migrations")
	client := goredis.NewClient(&goredis.Options{Addr: redisAddr, Password: os.Getenv("LGW_TEST_REDIS_PASSWORD"), ContextTimeoutEnabled: true})
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	// 使用真实 Fx 装配，验证连接、身份初始化与 HTTP 启动的先后顺序。
	boot := func(t *testing.T, success bool) {
		t.Helper()
		pc := pool.Config().ConnConfig
		// 环境变量优先于文件，必须固定目标，避免开发者已有配置把测试导向业务库。
		for name, value := range map[string]string{
			"LGW_SYSTEM_USE_POSTGRES":      "true",
			"LGW_SYSTEM_USE_REDIS":         "true",
			"LGW_SYSTEM_ADDR":              "127.0.0.1:0",
			"LGW_POSTGRES_HOST":            pc.Host,
			"LGW_POSTGRES_PORT":            fmt.Sprint(pc.Port),
			"LGW_POSTGRES_DATABASE":        pc.Database,
			"LGW_POSTGRES_USERNAME":        pc.User,
			"LGW_POSTGRES_PASSWORD":        pc.Password,
			"LGW_POSTGRES_SSL_MODE":        "disable",
			"LGW_REDIS_ADDR":               redisAddr,
			"LGW_REDIS_PASSWORD":           os.Getenv("LGW_TEST_REDIS_PASSWORD"),
			"LGW_REDIS_USECLUSTER":         "false",
			"LGW_JWT_SIGNING_KEY":          strings.Repeat("s", 32),
			"LGW_JWT_ISSUER":               "integration",
			"LGW_JWT_EXPIRES_TIME":         "30m",
			"LGW_JWT_SESSION_TIME":         "12h",
			"LGW_ADMIN_BOOTSTRAP_USERNAME": "admin",
			"LGW_ADMIN_BOOTSTRAP_PASSWORD": "",
		} {
			t.Setenv(name, value)
		}
		body := fmt.Sprintf(`system:
  addr: "127.0.0.1:0"
  use-postgres: true
  use-redis: true
postgres:
  host: %q
  port: %q
  database: %q
  username: %q
  password: %q
  ssl-mode: "disable"
redis:
  addr: %q
  password: %q
jwt:
  signing-key: %q
  issuer: "integration"
  expires-time: "30m"
  session-time: "12h"
admin:
  bootstrap-username: "admin"
`, pc.Host, fmt.Sprint(pc.Port), pc.Database, pc.User, pc.Password, redisAddr, os.Getenv("LGW_TEST_REDIS_PASSWORD"), strings.Repeat("s", 32))
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		var server *http.Server
		a := fx.New(app.Modules, fx.Supply(path), fx.NopLogger,
			fx.Decorate(func(*zap.Logger) *zap.Logger { return zap.NewNop() }), fx.Populate(&server))
		if err := a.Err(); err != nil {
			t.Fatal(err)
		}
		start, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := a.Start(start)
		cancel()
		if !success {
			if err == nil {
				_ = a.Stop(context.Background())
				t.Fatal("application started without identity schema")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := a.Stop(stop); err != nil {
				t.Error(err)
			}
		}()
		httpClient := &http.Client{Timeout: time.Second}
		response, err := httpClient.Get("http://" + server.Addr + "/admin/v1/auth/profile")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous profile returned %d", response.StatusCode)
		}
	}
	t.Run("startup does not auto migrate", func(t *testing.T) { boot(t, false) })

	t.Run("transaction rollback and concurrent migration", func(t *testing.T) {
		exec(t, "CREATE SCHEMA meta; CREATE TABLE meta.tenants (id int)")
		if err := postgres.Migrate(ctx, pool); err == nil {
			t.Fatal("conflicting schema must fail")
		}
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM public.schema_migrations").Scan(&count); err != nil || count != 0 {
			t.Fatalf("failed migration recorded as successful: %d %v", count, err)
		}
		var authSchema *string
		if err := pool.QueryRow(ctx, "SELECT to_regnamespace('auth')::text").Scan(&authSchema); err != nil || authSchema != nil {
			t.Fatal("DDL did not roll back", err)
		}
		exec(t, "DROP SCHEMA meta CASCADE")
		concurrently(t, func() error { return postgres.Migrate(ctx, pool) })
		if err := postgres.CheckSchema(ctx, pool); err != nil {
			t.Fatal(err)
		}
		exec(t, "UPDATE public.schema_migrations SET checksum='tampered'")
		if err := postgres.Migrate(ctx, pool); err == nil {
			t.Fatal("modified history accepted")
		}
		if err := postgres.CheckSchema(ctx, pool); err == nil {
			t.Fatal("startup accepted modified history")
		}
		// 仅在独立测试库内重建空模型，以恢复被故意破坏的测试账本。
		exec(t, "DROP SCHEMA auth CASCADE; DROP SCHEMA meta CASCADE; DROP TABLE public.schema_migrations")
		if err := postgres.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	})
	const username = "admin"
	const password = "correct integration password"
	t.Run("bootstrap requires secret and is idempotent", func(t *testing.T) {
		if err := postgres.BootstrapAdmin(ctx, pool, username, ""); err == nil {
			t.Fatal("missing first password accepted")
		}
		concurrently(t, func() error { return postgres.BootstrapAdmin(ctx, pool, username, password) })
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM auth.admin_users").Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		var before, after string
		if err := pool.QueryRow(ctx, "SELECT password_hash FROM auth.admin_users WHERE username=$1", username).Scan(&before); err != nil {
			t.Fatal(err)
		}
		if err := postgres.BootstrapAdmin(ctx, pool, username, ""); err != nil {
			t.Fatal(err)
		}
		if err := postgres.BootstrapAdmin(ctx, pool, username, "different bootstrap password"); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, "SELECT password_hash FROM auth.admin_users WHERE username=$1", username).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if before != after || before == password {
			t.Fatal("bootstrap overwrote password or stored plaintext")
		}
	})

	cfg := &config.Server{JWT: config.JWT{SigningKey: strings.Repeat("s", 32), Issuer: "integration", ExpiresTime: "30m", SessionTime: "12h"}}
	tokens, tokenTTL, sessionTTL, err := auth.NewTokens(cfg.JWT)
	if err != nil {
		t.Fatal(err)
	}
	passwords, err := auth.NewPasswords()
	if err != nil {
		t.Fatal(err)
	}
	service := application.New(postgres.NewAdminRepository(pool), cache.NewAdminSessions(client), tokens, passwords, tokenTTL, sessionTTL)
	router := httpiface.NewRouter(httpiface.RouterParams{Config: cfg, Logger: zap.NewNop(), Admin: service})
	request := func(t *testing.T, handler http.Handler, method, path, body, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d (%s)", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	rootTest := t
	login := func(t *testing.T, user, pw string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": user, "password": pw})
		w := request(t, router, "POST", "/admin/v1/auth/login", string(body), "", 200)
		var result struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Token == "" {
			t.Fatal("missing token", err)
		}
		c, err := tokens.Parse(result.Token)
		if err != nil {
			t.Fatal(err)
		}
		key := cache.SessionKey(c.UserID, c.SID)
		rootTest.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })
		ttl, err := client.PTTL(ctx, key).Result()
		if err != nil || ttl <= 0 || ttl > 12*time.Hour {
			t.Fatal("bad session TTL", ttl, err)
		}
		return result.Token
	}
	token := login(t, username, password)
	claims, err := tokens.Parse(token)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("login profile and errors", func(t *testing.T) {
		w := request(t, router, "GET", "/admin/v1/auth/profile", "", token, 200)
		var profile domain.Identity
		if err := json.Unmarshal(w.Body.Bytes(), &profile); err != nil {
			t.Fatal(err)
		}
		if profile.TenantID != nil || profile.OrgID != nil || profile.Scope != "platform" || !profile.MustChangePassword {
			t.Fatalf("unexpected profile %+v", profile)
		}
		if strings.Contains(w.Body.String(), "hash") || strings.Contains(w.Body.String(), `"password":`) {
			t.Fatal("secret leaked")
		}
		for _, body := range []string{
			`{"username":"missing","password":"incorrect"}`, `{"username":"admin","password":"incorrect"}`,
		} {
			w := request(t, router, "POST", "/admin/v1/auth/login", body, "", 401)
			if !strings.Contains(w.Body.String(), "invalid_admin_token") {
				t.Fatal("wrong error code")
			}
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", "", 401)
		request(t, router, "GET", "/admin/v1/auth/profile", "", "invalid", 401)
		request(t, router, "POST", "/admin/v1/auth/login", `{"username":"admin","extra":1}`, "", 400)
		request(t, router, "POST", "/admin/v1/auth/login", `{} {}`, "", 400)
		request(t, router, "POST", "/admin/v1/auth/login", strings.Repeat(" ", 4097), "", 400)
		for _, tc := range []struct {
			name    string
			expired bool
		}{
			{"bad signature", false}, {"expired", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				invalid := claims
				var raw string
				if tc.expired {
					invalid.IssuedAt = time.Now().Add(-time.Hour)
					invalid.ExpiresAt = time.Now().Add(-time.Minute)
					raw, err = tokens.Sign(invalid)
				} else {
					var c jwt.MapClaims
					_, _, err = jwt.NewParser().ParseUnverified(token, &c)
					if err == nil {
						raw, err = jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(strings.Repeat("x", 32)))
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				request(t, router, "GET", "/admin/v1/auth/profile", "", raw, 401)
			})
		}
	})

	t.Run("four scopes and relational isolation", func(t *testing.T) {
		tenant, otherTenant, org, child, otherOrg := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
		exec(t, "INSERT INTO meta.tenants(id,name,slug) VALUES ($1,'Tenant One','one'),($2,'Tenant Two','two')", tenant, otherTenant)
		exec(t, "INSERT INTO meta.orgs(id,tenant_id,name,slug) VALUES ($1,$2,'Org One','org-one'),($3,$4,'Other Org','other-org')", org, tenant, otherOrg, otherTenant)
		exec(t, "INSERT INTO meta.orgs(id,tenant_id,parent_id,name,slug) VALUES ($1,$2,$3,'Child','child')", child, tenant, org)
		for _, sql := range []string{
			fmt.Sprintf("INSERT INTO meta.orgs(id,tenant_id,parent_id,name,slug) VALUES ('%s','%s','%s','Bad Parent','bad-parent')", uuid.NewString(), tenant, otherOrg),
			fmt.Sprintf("INSERT INTO meta.orgs(id,tenant_id,parent_id,name,slug) VALUES ('%s','%s','%s','Self','self')", child, tenant, child),
		} {
			if _, err := pool.Exec(ctx, sql); err == nil {
				t.Fatal("invalid parent accepted")
			}
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			t.Fatal(err)
		}
		for _, scope := range []string{"tenant", "org", "app"} {
			roleID := uuid.NewString()
			exec(t, "INSERT INTO auth.roles(id,code,name,scope) VALUES ($1,$2,$3,$4)", roleID, scope, scope, scope)
			exec(t, `INSERT INTO auth.admin_users(id,username,password_hash,role_id,role_scope,tenant_id,org_id)
				VALUES ($1,$2,$3,$4,$5,$6,$7)`, uuid.NewString(), "user-"+scope, hash, roleID, scope, tenant, child)
			w := request(t, router, "GET", "/admin/v1/auth/profile", "", login(t, "user-"+scope, password), 200)
			var profile domain.Identity
			if err := json.Unmarshal(w.Body.Bytes(), &profile); err != nil {
				t.Fatal(err)
			}
			if profile.Scope != scope || profile.TenantID == nil || *profile.TenantID != tenant || profile.OrgID == nil || *profile.OrgID != child {
				t.Fatal("incorrect current identity")
			}
			for _, values := range [][2]any{{tenant, otherOrg}, {nil, nil}} {
				if _, err := pool.Exec(ctx, `INSERT INTO auth.admin_users(id,username,password_hash,role_id,role_scope,tenant_id,org_id)
					VALUES($1,$2,$3,$4,$5,$6,$7)`, uuid.NewString(), "invalid-"+scope, hash, roleID, scope, values[0], values[1]); err == nil {
					t.Fatal("invalid user ownership accepted")
				}
			}
		}
	})

	t.Run("online invalidation and bootstrap never revives", func(t *testing.T) {
		exec(t, "UPDATE auth.admin_users SET status='disabled' WHERE username=$1", username)
		request(t, router, "POST", "/admin/v1/auth/login", `{"username":"admin","password":"correct integration password"}`, "", 401)
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		if err := postgres.BootstrapAdmin(ctx, pool, username, password); err != nil {
			t.Fatal(err)
		}
		var status string
		if err := pool.QueryRow(ctx, "SELECT status FROM auth.admin_users WHERE username=$1", username).Scan(&status); err != nil || status != "disabled" {
			t.Fatal("bootstrap revived account", err)
		}
		exec(t, "UPDATE auth.admin_users SET deleted_at=now() WHERE username=$1", username)
		if err := postgres.BootstrapAdmin(ctx, pool, username, password); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		exec(t, "UPDATE auth.admin_users SET status='active',deleted_at=NULL,credential_version=credential_version+1 WHERE username=$1", username)
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		token = login(t, username, password)
		if err := postgres.InvalidateAdminSessions(ctx, pool); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		token = login(t, username, password)
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 200)
	})

	t.Run("missing expired corrupt sessions and dependency failures", func(t *testing.T) {
		current, err := tokens.Parse(token)
		if err != nil {
			t.Fatal(err)
		}
		key := cache.SessionKey(current.UserID, current.SID)
		saved, err := client.Get(ctx, key).Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Del(ctx, key).Err(); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		if err := client.Set(ctx, key, "invalid-json", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 503)
		if err := client.Set(ctx, key, saved, time.Millisecond).Err(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		if err := client.Set(ctx, key, saved, time.Hour).Err(); err != nil {
			t.Fatal(err)
		}
		deadRedis := goredis.NewClient(&goredis.Options{Addr: redisAddr})
		_ = deadRedis.Close()
		deadPool, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		deadPool.Close()
		for _, svc := range []*application.Service{
			application.New(postgres.NewAdminRepository(pool), cache.NewAdminSessions(deadRedis), tokens, passwords, tokenTTL, sessionTTL),
			application.New(postgres.NewAdminRepository(deadPool), cache.NewAdminSessions(client), tokens, passwords, tokenTTL, sessionTTL),
		} {
			broken := httpiface.NewRouter(httpiface.RouterParams{Config: cfg, Logger: zap.NewNop(), Admin: svc})
			request(t, broken, "GET", "/admin/v1/auth/profile", "", token, 503)
			request(t, broken, "POST", "/admin/v1/auth/login", `{"username":"admin","password":"correct integration password"}`, "", 503)
		}
		// 删除单例代表无法确认持久代际，不可当成匿名账号或正常空版本放行。
		exec(t, "DELETE FROM meta.config_revision")
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 503)
	})
	t.Run("real application restarts preserve password", func(t *testing.T) {
		exec(t, "INSERT INTO meta.config_revision(id,session_epoch) VALUES(1,3)")
		hash, err := auth.HashPassword("updated integration password")
		if err != nil {
			t.Fatal(err)
		}
		exec(t, "UPDATE auth.admin_users SET password_hash=$1,credential_version=credential_version+1 WHERE username=$2", hash, username)
		boot(t, true)
		boot(t, true)
		var actual string
		if err := pool.QueryRow(ctx, "SELECT password_hash FROM auth.admin_users WHERE username=$1", username).Scan(&actual); err != nil {
			t.Fatal(err)
		}
		if actual != hash {
			t.Fatal("restart reset password")
		}
	})
}

func concurrently(t *testing.T, operation func() error) {
	t.Helper()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- operation() }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestDisabledDependenciesRejectAuth 确保骨架模式保留探针但不会开启无认证业务入口。
func TestDisabledDependenciesRejectAuth(t *testing.T) {
	router := httpiface.NewRouter(httpiface.RouterParams{Config: &config.Server{}, Logger: zap.NewNop()})
	for _, tc := range []struct {
		method, path, body, token string
		status                    int
	}{
		{"GET", "/health", "", "", 200}, {"GET", "/admin/v1/ping", "", "", 200},
		{"GET", "/admin/v1/auth/profile", "", "", 401}, {"GET", "/admin/v1/auth/profile", "", "any-token", 503},
		{"POST", "/admin/v1/auth/login", `{"username":"admin","password":"long enough password"}`, "", 503},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s: %d (%s)", tc.path, w.Code, w.Body.String())
		}
	}
}
