package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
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
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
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
	exec(t, "DROP SCHEMA IF EXISTS audit CASCADE; DROP SCHEMA IF EXISTS auth CASCADE; DROP SCHEMA IF EXISTS meta CASCADE; DROP TABLE IF EXISTS public.schema_migrations")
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
			"LGW_JWT_BUFFER_TIME":          "5m",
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
		exec(t, "DROP SCHEMA IF EXISTS audit CASCADE; DROP SCHEMA auth CASCADE; DROP SCHEMA meta CASCADE; DROP TABLE public.schema_migrations")
		if err := postgres.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	})
	const username = "admin"
	const password = "correct integration password"
	t.Run("bootstrap requires secret and is idempotent", func(t *testing.T) {
		if err := bootstrapAdmin(ctx, pool, username, ""); err == nil {
			t.Fatal("missing first password accepted")
		}
		concurrently(t, func() error { return bootstrapAdmin(ctx, pool, username, password) })
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM auth.admin_users").Scan(&count); err != nil || count != 1 {
			t.Fatal(count, err)
		}
		var before, after string
		if err := pool.QueryRow(ctx, "SELECT password_hash FROM auth.admin_users WHERE username=$1", username).Scan(&before); err != nil {
			t.Fatal(err)
		}
		if err := bootstrapAdmin(ctx, pool, username, ""); err != nil {
			t.Fatal(err)
		}
		if err := bootstrapAdmin(ctx, pool, username, "different bootstrap password"); err != nil {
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
	service := application.NewAuthService(postgres.NewAdminRepository(pool), cache.NewAdminSessions(client), tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute)
	router := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(service), Config: cfg, Logger: zap.NewNop(), Admin: service})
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
	// 同一后端的两个实例共享在线状态，不依靠实例本地撤销缓存。
	t.Run("session lifecycle across instances", func(t *testing.T) {
		const user, oldPassword, newPassword = "session-user", "original session password", "replacement session password"
		if err := bootstrapAdmin(ctx, pool, user, oldPassword); err != nil {
			t.Fatal(err)
		}
		second := application.NewAuthService(postgres.NewAdminRepository(pool), cache.NewAdminSessions(client), tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute)
		secondRouter := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(second), Config: cfg, Logger: zap.NewNop(), Admin: second})
		router.GET("/admin/v1/restricted", adminhttp.Authenticate(service, domain.AccessManagement), func(c *gin.Context) { c.Status(204) })
		raw := login(t, user, oldPassword)
		c, _ := tokens.Parse(raw)
		store := cache.NewAdminSessions(client)
		request(t, router, "GET", "/admin/v1/restricted", "", raw, 403)
		request(t, secondRouter, "POST", "/admin/v1/auth/logout", "", raw, 204)
		request(t, router, "POST", "/admin/v1/auth/logout", "", raw, 204)
		request(t, router, "GET", "/admin/v1/auth/profile", "", raw, 401)

		// 构造临期凭证，不等待真实半小时；状态和签名仍由生产实现读写。
		nearExpiry := func(t *testing.T, absoluteRemaining time.Duration) (string, domain.Session) {
			t.Helper()
			raw := login(t, user, oldPassword)
			claims, _ := tokens.Parse(raw)
			session, err := store.Get(ctx, claims.UserID, claims.SID)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Truncate(time.Second)
			session.IssuedAt, session.TokenIssuedAt = now.Add(-29*time.Minute), now.Add(-29*time.Minute)
			session.TokenExpiresAt = now.Add(time.Minute)
			if absoluteRemaining > 0 {
				session.AbsoluteExpiresAt = now.Add(absoluteRemaining)
			}
			claims.IssuedAt, claims.ExpiresAt = session.TokenIssuedAt, session.TokenExpiresAt
			body, _ := json.Marshal(session)
			if err := client.Set(ctx, cache.SessionKey(claims.UserID, claims.SID), body, time.Until(session.AbsoluteExpiresAt)).Err(); err != nil {
				t.Fatal(err)
			}
			raw, err = tokens.Sign(claims)
			if err != nil {
				t.Fatal(err)
			}
			return raw, session
		}
		near, initial := nearExpiry(t, 0)
		var wg sync.WaitGroup
		responses := make(chan *httptest.ResponseRecorder, 16)
		for i := 0; i < cap(responses); i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				r := router
				if i%2 == 0 {
					r = secondRouter
				}
				req := httptest.NewRequest("GET", "/admin/v1/auth/profile", nil)
				req.Header.Set("Authorization", "Bearer "+near)
				req.Header.Set("Origin", "https://console.example")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				responses <- w
			}(i)
		}
		wg.Wait()
		close(responses)
		var renewed string
		for w := range responses {
			if w.Code != 200 || w.Header().Get("X-New-Token") == "" {
				t.Fatalf("renewal failed: %d %s", w.Code, w.Body.String())
			}
			if renewed != "" && renewed != w.Header().Get("X-New-Token") {
				t.Fatal("concurrent renewal produced different generations")
			}
			renewed = w.Header().Get("X-New-Token")
			if !strings.Contains(w.Header().Get("Access-Control-Expose-Headers"), "X-New-Token") || w.Header().Get("X-New-Expires-At") == "" {
				t.Fatal("missing renewal headers")
			}
		}
		next, err := store.Get(ctx, initial.UserID, initial.SID)
		if err != nil || next.JTI == initial.JTI || next.PreviousJTI != initial.JTI || !next.AbsoluteExpiresAt.Equal(initial.AbsoluteExpiresAt) {
			t.Fatal("invalid rotation", err)
		}
		request(t, secondRouter, "GET", "/admin/v1/auth/profile", "", renewed, 200)
		// 宽限结束只淘汰上一代；当前 JWT 继续有效。
		next.PreviousValidUntil = time.Now().UTC().Add(-time.Second)
		body, _ := json.Marshal(next)
		if err := client.Set(ctx, cache.SessionKey(next.UserID, next.SID), body, time.Until(next.AbsoluteExpiresAt)).Err(); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", near, 401)
		request(t, secondRouter, "GET", "/admin/v1/auth/profile", "", renewed, 200)
		request(t, secondRouter, "POST", "/admin/v1/auth/logout", "", renewed, 204)
		if _, err := store.Rotate(ctx, next, initial); !errors.Is(err, domain.ErrInvalid) {
			t.Fatal("late renewal recreated logout", err)
		}

		// 同时触发退出和续签：无论谁先获得 Redis 原子执行权，最终都必须没有 sid。
		for i := 0; i < 4; i++ {
			racing, snapshot := nearExpiry(t, 0)
			start := make(chan struct{})
			renewResult := make(chan error, 1)
			logoutResult := make(chan error, 1)
			go func() { <-start; _, _, _, err := service.AuthenticateAndRenew(ctx, racing); renewResult <- err }()
			go func() { <-start; logoutResult <- second.Logout(ctx, racing) }()
			close(start)
			if err := <-logoutResult; err != nil {
				t.Fatal(err)
			}
			if err := <-renewResult; err != nil && !errors.Is(err, domain.ErrInvalid) {
				t.Fatal(err)
			}
			if _, err := store.Get(ctx, snapshot.UserID, snapshot.SID); !errors.Is(err, domain.ErrInvalid) {
				t.Fatal("logout lost race", err)
			}
			if _, err := second.Authenticate(ctx, racing); !errors.Is(err, domain.ErrInvalid) {
				t.Fatal("logout replay accepted", err)
			}
		}

		// 续签的截止严格封顶；到达绝对截止后，不再次轮换。
		bounded, boundedSession := nearExpiry(t, 2*time.Minute)
		w := request(t, router, "GET", "/admin/v1/auth/profile", "", bounded, 200)
		boundedClaims, err := tokens.Parse(w.Header().Get("X-New-Token"))
		if err != nil || !boundedClaims.ExpiresAt.Equal(boundedSession.AbsoluteExpiresAt) {
			t.Fatal("absolute expiry extended", err)
		}
		w = request(t, secondRouter, "GET", "/admin/v1/auth/profile", "", w.Header().Get("X-New-Token"), 200)
		if w.Header().Get("X-New-Token") != "" {
			t.Fatal("rotated at absolute deadline")
		}

		// 已关闭的 Redis 必须显式失败，不能声称退出成功。
		dead := goredis.NewClient(&goredis.Options{Addr: redisAddr})
		_ = dead.Close()
		unavailable := application.NewAuthService(postgres.NewAdminRepository(pool), cache.NewAdminSessions(dead), tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute)
		if err := unavailable.Logout(ctx, renewed); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal("logout hid dependency failure", err)
		}

		// 保存的旧会话即使恢复到 Redis，新 PG epoch 仍让两个实例拒绝它。
		recoverToken := login(t, user, oldPassword)
		recoverClaims, _ := tokens.Parse(recoverToken)
		saved, _ := store.Get(ctx, recoverClaims.UserID, recoverClaims.SID)
		request(t, router, "POST", "/admin/v1/auth/logout", "", recoverToken, 204)
		if err := application.InvalidateSessions(ctx, postgres.NewAdminRepository(pool)); err != nil {
			t.Fatal(err)
		}
		if err := store.Create(ctx, saved); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", recoverToken, 401)
		request(t, secondRouter, "GET", "/admin/v1/auth/profile", "", recoverToken, 401)

		// 改密失败不更改密码/版本；成功时即便 Redis 清理失败，所有旧会话也失效。
		current := login(t, user, oldPassword)
		another := login(t, user, oldPassword)
		changeBody := func(old, new string) string {
			b, _ := json.Marshal(map[string]string{"old_password": old, "new_password": new})
			return string(b)
		}
		request(t, router, "PUT", "/admin/v1/auth/password", changeBody("wrong password", newPassword), current, 400)
		request(t, router, "PUT", "/admin/v1/auth/password", changeBody(oldPassword, "short"), current, 400)
		request(t, router, "PUT", "/admin/v1/auth/password", changeBody(oldPassword, oldPassword), current, 400)
		exec(t, "ALTER TABLE audit.admin_events ADD CONSTRAINT reject_password_test CHECK (action <> 'admin.password_changed')")
		request(t, router, "PUT", "/admin/v1/auth/password", changeBody(oldPassword, newPassword), current, 503)
		exec(t, "ALTER TABLE audit.admin_events DROP CONSTRAINT reject_password_test")
		request(t, secondRouter, "GET", "/admin/v1/auth/profile", "", current, 200)
		failedCleanup := application.NewAuthService(postgres.NewAdminRepository(pool), deleteFailure{store}, tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute)
		changeRouter := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(failedCleanup), Config: cfg, Logger: zap.NewNop(), Admin: failedCleanup})
		request(t, changeRouter, "PUT", "/admin/v1/auth/password", changeBody(oldPassword, newPassword), current, 204)
		for _, token := range []string{current, another} {
			request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
			request(t, secondRouter, "GET", "/admin/v1/auth/profile", "", token, 401)
		}
		cc, _ := tokens.Parse(current)
		if _, err := store.Get(ctx, cc.UserID, cc.SID); err != nil {
			t.Fatal("test did not preserve failed-cleanup session", err)
		}
		newToken := login(t, user, newPassword)
		request(t, router, "GET", "/admin/v1/restricted", "", newToken, 204)
		var events int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit.admin_events WHERE actor_user_id=$1 AND action='admin.password_changed'
		AND NOT (before_safe::text LIKE '%password_hash%' OR after_safe::text LIKE '%password_hash%')`, c.UserID).Scan(&events); err != nil || events != 1 {
			t.Fatal("missing atomic safe audit", events, err)
		}
		// 两个请求使用相同旧密码并发改密，只允许一次持久提交。
		results := make(chan error, 2)
		start := make(chan struct{})
		for _, svc := range []*application.AuthService{service, second} {
			go func(svc *application.AuthService) {
				<-start
				results <- svc.ChangePassword(ctx, newToken, newPassword, "final session password", "concurrent-password")
			}(svc)
		}
		close(start)
		successes := 0
		for i := 0; i < 2; i++ {
			err := <-results
			if err == nil {
				successes++
			} else if !errors.Is(err, domain.ErrInvalid) && !errors.Is(err, domain.ErrPassword) {
				t.Fatal(err)
			}
		}
		if successes != 1 {
			t.Fatalf("concurrent password commits: %d", successes)
		}
		// 重建服务保留仍有效的会话，但已删除或丢失的 sid 只能重新登录。
		fresh := login(t, user, "final session password")
		freshClaims, _ := tokens.Parse(fresh)
		restarted := application.NewAuthService(postgres.NewAdminRepository(pool), store, tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute)
		if _, err := restarted.Authenticate(ctx, fresh); err != nil {
			t.Fatal("restart lost valid Redis session", err)
		}
		if err := store.Delete(ctx, freshClaims.UserID, freshClaims.SID); err != nil {
			t.Fatal(err)
		}
		if _, err := restarted.Authenticate(ctx, fresh); !errors.Is(err, domain.ErrInvalid) {
			t.Fatal("restart revived missing session", err)
		}
	})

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
		if err := bootstrapAdmin(ctx, pool, username, password); err != nil {
			t.Fatal(err)
		}
		var status string
		if err := pool.QueryRow(ctx, "SELECT status FROM auth.admin_users WHERE username=$1", username).Scan(&status); err != nil || status != "disabled" {
			t.Fatal("bootstrap revived account", err)
		}
		exec(t, "UPDATE auth.admin_users SET deleted_at=now() WHERE username=$1", username)
		if err := bootstrapAdmin(ctx, pool, username, password); err != nil {
			t.Fatal(err)
		}
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		exec(t, "UPDATE auth.admin_users SET status='active',deleted_at=NULL,credential_version=credential_version+1 WHERE username=$1", username)
		request(t, router, "GET", "/admin/v1/auth/profile", "", token, 401)
		token = login(t, username, password)
		if err := application.InvalidateSessions(ctx, postgres.NewAdminRepository(pool)); err != nil {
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
		for _, svc := range []*application.AuthService{
			application.NewAuthService(postgres.NewAdminRepository(pool), cache.NewAdminSessions(deadRedis), tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute),
			application.NewAuthService(postgres.NewAdminRepository(deadPool), cache.NewAdminSessions(client), tokens, passwords, tokenTTL, sessionTTL, 5*time.Minute),
		} {
			broken := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(svc), Config: cfg, Logger: zap.NewNop(), Admin: svc})
			request(t, broken, "GET", "/admin/v1/auth/profile", "", token, 503)
			request(t, broken, "POST", "/admin/v1/auth/login", `{"username":"admin","password":"correct integration password"}`, "", 503)
		}
		// 删除会话失效版本所在的单例记录后，无法核对会话是否有效，必须返回不可用错误，不能按空版本放行。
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

// TestDisabledDependenciesRejectAuth 验证关闭数据库和 Redis 后探针仍可访问，但业务接口不会放行匿名请求。
func TestDisabledDependenciesRejectAuth(t *testing.T) {
	router := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(nil), Config: &config.Server{}, Logger: zap.NewNop()})
	for _, tc := range []struct {
		method, path, body, token string
		status                    int
	}{
		{"GET", "/health", "", "", 200}, {"GET", "/admin/v1/ping", "", "", 200},
		{"GET", "/admin/v1/auth/profile", "", "", 401}, {"GET", "/admin/v1/auth/profile", "", "any-token", 503},
		{"POST", "/admin/v1/auth/login", `{"username":"admin","password":"long enough password"}`, "", 503},
		{"POST", "/admin/v1/auth/logout", "", "", 401},
		{"POST", "/admin/v1/auth/logout", "", "any-token", 503},
		{"PUT", "/admin/v1/auth/password", "{}", "", 401},
		{"PUT", "/admin/v1/auth/password", "{}", "any-token", 503},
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

// deleteFailure 只模拟提交后清理失败，其他 Redis 操作仍使用真实实例。
type deleteFailure struct{ domain.Sessions }

func (deleteFailure) Delete(context.Context, string, string) error { return domain.ErrUnavailable }
