package http_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hylzz/long-gateway/config"
	configloader "github.com/hylzz/long-gateway/internal/infrastructure/config"
	"github.com/hylzz/long-gateway/internal/infrastructure/logger"
	httpiface "github.com/hylzz/long-gateway/internal/interfaces/http"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
)

// startTestServer boots a real gin engine on an ephemeral port using a config
// tuned for tests (redis + postgres disabled). It returns the base URL and a
// shutdown function.
func startTestServer(t *testing.T, cfg *config.Server) (baseURL string, shutdown func()) {
	t.Helper()
	log, err := logger.New(cfg)
	if err != nil {
		t.Fatalf("failed to init logger: %v", err)
	}
	router := httpiface.NewRouter(httpiface.RouterParams{UserHandler: adminhttp.NewUserHandler(nil), RoleHandler: adminhttp.NewRoleHandler(nil), MenuHandler: adminhttp.NewMenuHandler(nil), APIHandler: adminhttp.NewAPIHandler(nil), AuthHandler: adminhttp.NewAuthHandler(nil), Config: cfg, Logger: log})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	srv := &http.Server{Handler: router}
	go func() { _ = srv.Serve(ln) }()
	baseURL = "http://" + ln.Addr().String()

	// wait until the server answers /health
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(baseURL + "/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return baseURL, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// testConfig returns a minimal config with redis/postgres disabled.
func testConfig() *config.Server {
	return &config.Server{
		System: config.System{Addr: "127.0.0.1:0", UseRedis: false, UsePostgres: false},
		App:    config.App{Node: "test", AppID: "long-gateway", Env: "test"},
		Zap: config.Zap{
			Level:        "info",
			Format:       "console",
			LogInConsole: false,
		},
		Cors: config.CORS{Mode: "allow-all"},
	}
}

// testConfigFromYAML writes the given yaml body to a temp file and loads it.
func testConfigFromYAML(t *testing.T, body string) *config.Server {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := configloader.Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	cfg.System.Addr = "127.0.0.1:0"
	return cfg
}

func doGet(baseURL, path string) (*http.Response, []byte, error) {
	resp, err := http.Get(baseURL + path)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b, nil
}

func assertStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("status: got %d, want %d", resp.StatusCode, want)
	}
}

func assertHeaderPresent(t *testing.T, resp *http.Response, key string) {
	t.Helper()
	if v := resp.Header.Get(key); v == "" {
		t.Fatalf("header %s missing", key)
	}
}

func assertBodyContains(t *testing.T, body []byte, sub string) {
	t.Helper()
	if !strings.Contains(string(body), sub) {
		t.Fatalf("body: got %q, want substring %q", string(body), sub)
	}
}
