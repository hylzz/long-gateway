package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	rootconfig "github.com/hylzz/long-gateway/config"
)

func writeConfig(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigPathPriority(t *testing.T) {
	explicit := filepath.Join(t.TempDir(), "explicit.yaml")
	env := filepath.Join(t.TempDir(), "env.yaml")
	writeConfig(t, explicit, "system:\n  addr: ':9001'\n")
	writeConfig(t, env, "system:\n  addr: ':9002'\n")
	t.Setenv("LGW_CONFIG", env)
	for _, tt := range []struct{ path, want string }{
		{explicit, ":9001"}, {"", ":9002"},
	} {
		cfg, err := Load(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.System.Addr != tt.want {
			t.Fatalf("addr = %q, want %q", cfg.System.Addr, tt.want)
		}
	}
	t.Setenv("LGW_CONFIG", "")
	if got := ResolvePath(""); got != filepath.Join("configs", "config.yaml") {
		t.Fatalf("default path = %q", got)
	}
}

func TestEnvironmentOverridesMissingAndExistingFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig(t, path, "system:\n  addr: ':9000'\n  use-redis: false\npostgres:\n  password: yaml-password\n")
	t.Setenv("LGW_SYSTEM_USE_REDIS", "true")
	t.Setenv("LGW_SYSTEM_READ_TIMEOUT", "12")
	t.Setenv("LGW_POSTGRES_PASSWORD", "")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.System.UseRedis || cfg.System.ReadTimeout != 12 || cfg.Postgres.Password != "" {
		t.Fatal("environment values did not override YAML and missing fields")
	}
}

func TestBootstrapPasswordOnlyComesFromEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig(t, path, "system:\n  addr: ':9000'\nadmin:\n  bootstrap-password: ignored-file-secret\n")
	for _, secret := range []string{"", " secret from environment "} {
		t.Setenv("LGW_ADMIN_BOOTSTRAP_PASSWORD", secret)
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Admin.BootstrapPassword != secret {
			t.Fatal("bootstrap password was altered or loaded from YAML")
		}
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	for _, tt := range []struct{ name, body string }{
		{"invalid yaml", "system: ["},
		{"empty config", ""},
		{"invalid address", "system:\n  addr: invalid\n"},
		{"invalid cors mode", "system:\n  addr: ':9000'\ncors:\n  mode: typo\n"},
		{"negative timeout", "system:\n  addr: ':9000'\n  read-timeout: -1\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeConfig(t, path, tt.body)
			if _, err := Load(path); err == nil {
				t.Fatal("expected invalid config to fail")
			}
		})
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("expected missing file to fail")
	}
}

func TestLoadErrorsDoNotExposeConfigValues(t *testing.T) {
	const secret = "private-signing-key"
	for _, body := range []string{
		"system:\n  addr: ':9000'\njwt:\n  signing-key: [" + secret,
		"system:\n  addr: ':9000'\njwt:\n  signing-key:\n    value: " + secret,
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		writeConfig(t, path, body)
		_, err := Load(path)
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("expected sanitized config error, got %v", err)
		}
	}
}

func TestWatchReloadAndClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeConfig(t, path, "system:\n  addr: ':9000'\ncors:\n  mode: allow-all\n")
	changes := make(chan string, 16)
	failures := make(chan error, 16)
	var callbacks atomic.Int64
	closeWatch, err := Watch(path, func(cfg *rootconfig.Server) {
		callbacks.Add(1)
		select {
		case changes <- cfg.Cors.Mode:
		default:
		}
	}, func(err error) {
		select {
		case failures <- err:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeWatch != nil {
			_ = closeWatch()
		}
	})
	// 原子替换是常见保存方式，必须在后续保存中继续收到事件。
	replacement := filepath.Join(dir, "replacement.yaml")
	writeConfig(t, replacement, "system:\n  addr: ':9000'\ncors:\n  mode: strict-whitelist\n")
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	select {
	case mode := <-changes:
		if mode != "strict-whitelist" {
			t.Fatalf("mode = %q", mode)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no reload after atomic replacement")
	}
	writeConfig(t, path, "cors: [")
	select {
	case <-failures:
	case <-time.After(3 * time.Second):
		t.Fatal("invalid reload was not reported")
	}
	if err := closeWatch(); err != nil {
		t.Fatal(err)
	}
	closeWatch = nil
	count := callbacks.Load()
	writeConfig(t, path, "system:\n  addr: ':9000'\n")
	if callbacks.Load() != count {
		t.Fatal("callback ran after watcher closed")
	}
}
