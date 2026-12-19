package http_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// US2: GET /health returns 200 + {"status":"ok"}.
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

// Control plane group: GET /admin/v1/ping returns 200 + {"pong":true}.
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

// US12: X-Request-Id is present in the response header (RequestMeta middleware).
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

// US12: an inbound X-Request-Id is echoed back.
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

// US8: server starts with redis disabled (/health still 200).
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

// US11: CORS allow-all mode returns permissive CORS headers.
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

// US11: CORS strict-whitelist rejects unknown origins on non-health routes.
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
	// admin/v1/ping is not /health, so strict-whitelist should forbid it.
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status: got %d, want %d (strict-whitelist should reject unknown origin)", resp.StatusCode, http.StatusForbidden)
	}
}

// US11: CORS strict-whitelist still allows /health (liveness probe).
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
