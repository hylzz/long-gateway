package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hylzz/long-gateway/config"
)

func TestCORSAllowAllSetsHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(staticCORS(&config.CORS{Mode: "allow-all"}))
	r.GET("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Origin", "https://app.example.com")
	r.ServeHTTP(w, req)

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("allow-origin: got %q, want %q", got, "https://app.example.com")
	}
	if !strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), http.MethodPatch) {
		t.Fatal("allow-all preflight must support PATCH admin endpoints")
	}
	if w.Header().Get("Vary") != "Origin" {
		t.Fatal("origin-specific responses must vary by Origin")
	}
}

func TestCORSAllowAllOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(staticCORS(&config.CORS{Mode: "allow-all"}))
	r.GET("/x", func(c *gin.Context) {})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "/x", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("options status: got %d, want %d", w.Code, http.StatusNoContent)
	}
}

func TestCORSStrictWhitelistForbidsUnknown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(staticCORS(&config.CORS{Mode: "strict-whitelist", Whitelist: []config.CORSWhitelist{
		{AllowOrigin: "https://trusted.example.com"},
	}}))
	r.GET("/admin", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status: got %d, want %d", w.Code, http.StatusForbidden)
	}
}

func TestCORSStrictWhitelistAllowsHealth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(staticCORS(&config.CORS{Mode: "strict-whitelist"}))
	r.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status: got %d, want %d", w.Code, http.StatusOK)
	}
}

func TestCORSWhitelistAllowsKnownOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(staticCORS(&config.CORS{Mode: "whitelist", Whitelist: []config.CORSWhitelist{
		{AllowOrigin: "https://trusted.example.com", AllowMethods: "GET", AllowHeaders: "Content-Type"},
	}}))
	r.GET("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("Origin", "https://trusted.example.com")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status: got %d, want %d", w.Code, http.StatusOK)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://trusted.example.com" {
		t.Fatalf("allow-origin: got %q, want %q", got, "https://trusted.example.com")
	}
}

// staticCORS 为固定配置场景提供快照读取函数。
func staticCORS(cfg *config.CORS) gin.HandlerFunc {
	return CORS(func() config.CORS { return *cfg })
}

func TestCORSSessionHeadersForAllModes(t *testing.T) {
	for _, mode := range []string{config.CORSModeAllowAll, config.CORSModeStrictWhitelist} {
		t.Run(mode, func(t *testing.T) {
			r := gin.New()
			r.Use(staticCORS(&config.CORS{Mode: mode, Whitelist: []config.CORSWhitelist{{AllowOrigin: "https://console.example", ExposeHeaders: "X-Custom,x-new-token"}}}))
			r.GET("/admin/v1/auth/profile", func(c *gin.Context) { c.Status(200) })
			req := httptest.NewRequest("GET", "/admin/v1/auth/profile", nil)
			req.Header.Set("Origin", "https://console.example")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			exposed := strings.ToLower(w.Header().Get("Access-Control-Expose-Headers"))
			if !strings.Contains(exposed, "x-new-token") || !strings.Contains(exposed, "x-new-expires-at") {
				t.Fatal("missing renewal headers", exposed)
			}
			if mode == config.CORSModeStrictWhitelist && (!strings.Contains(exposed, "x-custom") || strings.Count(exposed, "x-new-token") != 1) {
				t.Fatal("overwrote or duplicated existing expose headers", exposed)
			}
		})
	}
}
