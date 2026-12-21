package http_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestHealthEndpoint 验证 GET /health 返回 200 和 {"status":"ok"}。
func TestHealthEndpoint(t *testing.T) {
	cfg := testConfig()
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	resp, body, err := doGet(baseURL, "/health")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	assertStatus(t, resp, http.StatusOK)
	assertBodyContains(t, body, `"status":"ok"`)
}

// TestAdminPingEndpoint 验证控制面探针返回 200 和 {"pong":true}。
func TestAdminPingEndpoint(t *testing.T) {
	cfg := testConfig()
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	resp, body, err := doGet(baseURL, "/admin/v1/ping")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	assertStatus(t, resp, http.StatusOK)
	assertBodyContains(t, body, `"pong":true`)
}

// TestRequestIDHeader 验证未传入请求标识时，RequestMeta 生成 X-Request-Id 响应头。
func TestRequestIDHeader(t *testing.T) {
	cfg := testConfig()
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	resp, _, err := doGet(baseURL, "/health")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	assertHeaderPresent(t, resp, "X-Request-Id")
}

// TestRequestIDEchoed 验证响应返回客户端传入的有效 X-Request-Id。
func TestRequestIDEchoed(t *testing.T) {
	cfg := testConfig()
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	req, _ := http.NewRequest(http.MethodGet, baseURL+"/health", nil)
	req.Header.Set("X-Request-Id", "trace-abc-123")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("X-Request-Id"); got != "trace-abc-123" {
		t.Fatalf("X-Request-Id: got %q, want %q", got, "trace-abc-123")
	}
}

// TestStartsWithRedisDisabled 验证关闭 Redis 时服务仍可启动，/health 继续返回 200。
func TestStartsWithRedisDisabled(t *testing.T) {
	cfg := testConfig()
	if cfg.System.UseRedis {
		t.Fatal("expected redis disabled in test config")
	}
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	resp, _, err := doGet(baseURL, "/health")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	assertStatus(t, resp, http.StatusOK)
}

// TestCORSAllowAll 验证 CORS allow-all 模式返回允许跨域的响应头。
func TestCORSAllowAll(t *testing.T) {
	cfg := testConfig()
	cfg.Cors.Mode = "allow-all"
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	req, _ := http.NewRequest(http.MethodGet, baseURL+"/admin/v1/ping", nil)
	req.Header.Set("Origin", "https://console.example.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got == "" {
		t.Fatal("expected Access-Control-Allow-Origin header in allow-all mode")
	}
}

// TestCORSStrictWhitelistRejects 验证 CORS 严格白名单模式拒绝非探针路由上的未知 Origin。
func TestCORSStrictWhitelistRejects(t *testing.T) {
	cfg := testConfig()
	cfg.Cors.Mode = "strict-whitelist"
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	req, _ := http.NewRequest(http.MethodGet, baseURL+"/admin/v1/ping", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	// /admin/v1/ping 位于控制面分组，仍受严格跨域白名单限制。
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status: got %d, want %d (strict-whitelist should reject unknown origin)", resp.StatusCode, http.StatusForbidden)
	}
}

// TestCORSStrictWhitelistAllowsHealth 验证严格跨域白名单不影响顶层存活探针 /health。
func TestCORSStrictWhitelistAllowsHealth(t *testing.T) {
	cfg := testConfig()
	cfg.Cors.Mode = "strict-whitelist"
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()

	resp, _, err := doGet(baseURL, "/health")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	assertStatus(t, resp, http.StatusOK)
}

// TestConfigLoadFromYAML 验证首次加载，实际文件重载由应用集成测试覆盖。
func TestConfigLoadFromYAML(t *testing.T) {
	body := `
system:
  addr: ":9999"
  use-redis: false
  use-postgres: false
app:
  node: "node-x"
  app-id: "lgw"
  env: "prod"
zap:
  level: "warn"
  format: "json"
  log-in-console: false
cors:
  mode: "whitelist"
`
	cfg := testConfigFromYAML(t, body)
	if cfg.App.Node != "node-x" {
		t.Fatalf("node: got %q, want %q", cfg.App.Node, "node-x")
	}
	if cfg.Cors.Mode != "whitelist" {
		t.Fatalf("cors mode: got %q, want %q", cfg.Cors.Mode, "whitelist")
	}
}

// TestErrorEnvelopeShape 验证路由和 CORS 错误均使用统一响应格式。
func TestErrorEnvelopeShape(t *testing.T) {
	cfg := testConfig()
	cfg.Cors.Mode = "strict-whitelist"
	baseURL, shutdown := startTestServer(t, cfg)
	defer shutdown()
	for _, tt := range []struct {
		name, method, path, code string
		status                   int
	}{
		{"not found", http.MethodGet, "/nonexistent", "not_found", http.StatusNotFound},
		{"method not allowed", http.MethodPost, "/health", "method_not_allowed", http.StatusMethodNotAllowed},
		{"cors denied", http.MethodGet, "/admin/v1/ping", "cors_origin_denied", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, baseURL+tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", "https://untrusted.example.com")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			assertStatus(t, resp, tt.status)
			var body struct {
				Error struct {
					Code      string         `json:"code"`
					RequestID string         `json:"request_id"`
					Details   map[string]any `json:"details"`
				} `json:"error"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Error.Code != tt.code || body.Error.RequestID == "" || body.Error.RequestID != resp.Header.Get("X-Request-Id") || body.Error.Details == nil {
				t.Fatalf("unexpected error envelope: %+v", body)
			}
		})
	}
}
