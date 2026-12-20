package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

func TestRespondErrorPreservesResponseContract(t *testing.T) {
	tests := []struct {
		name                  string
		err                   error
		status                int
		code, message, kind   string
		challenge, retryAfter string
	}{
		{"password required", domain.ErrPasswordRequired, http.StatusForbidden, "password_change_required", "password change required", "authentication_error", "", ""},
		{"input", domain.ErrInput, http.StatusBadRequest, "invalid_request", "invalid admin request", "request_error", "", ""},
		{"forbidden", domain.ErrForbidden, http.StatusForbidden, "admin_permission_denied", "admin permission denied", "request_error", "", ""},
		{"not found", domain.ErrNotFound, http.StatusNotFound, "admin_resource_not_found", "admin resource not found", "request_error", "", ""},
		{"conflict", domain.ErrConflict, http.StatusConflict, "admin_resource_conflict", "admin resource conflict", "request_error", "", ""},
		{"password", domain.ErrPassword, http.StatusBadRequest, "invalid_request", "invalid password change", "request_error", "", ""},
		{"invalid credentials", domain.ErrInvalid, http.StatusUnauthorized, "invalid_admin_token", "invalid admin credentials", "authentication_error", "Bearer", ""},
		{"busy", domain.ErrBusy, http.StatusTooManyRequests, "admin_login_busy", "login temporarily busy", "rate_limit_error", "", "1"},
		{"unavailable", domain.ErrUnavailable, http.StatusServiceUnavailable, "admin_auth_unavailable", "admin authentication unavailable", "server_error", "", ""},
		{"unknown", errors.New("private storage failure"), http.StatusServiceUnavailable, "admin_auth_unavailable", "admin authentication unavailable", "server_error", "", ""},
		{"password required takes priority", errors.Join(domain.ErrInvalid, domain.ErrPasswordRequired), http.StatusForbidden, "password_change_required", "password change required", "authentication_error", "", ""},
		{"input takes priority", errors.Join(domain.ErrBusy, domain.ErrInput), http.StatusBadRequest, "invalid_request", "invalid admin request", "request_error", "", ""},
		{"invalid credentials takes priority", errors.Join(domain.ErrBusy, domain.ErrInvalid), http.StatusUnauthorized, "invalid_admin_token", "invalid admin credentials", "authentication_error", "Bearer", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, wrapped := range []bool{false, true} {
				t.Run(fmt.Sprintf("wrapped=%t", wrapped), func(t *testing.T) {
					err := test.err
					if wrapped {
						err = fmt.Errorf("private operation context: %w", err)
					}
					engine := gin.New()
					continued := false
					engine.GET("/", func(c *gin.Context) {
						c.Set(httperr.RequestIDKey, "request-error")
						respondError(c, err)
					}, func(c *gin.Context) {
						continued = true
					})
					response := httptest.NewRecorder()
					engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

					if response.Code != test.status || continued {
						t.Fatalf("status=%d, want=%d, continued=%t", response.Code, test.status, continued)
					}
					if response.Header().Get("WWW-Authenticate") != test.challenge || response.Header().Get("Retry-After") != test.retryAfter {
						t.Fatal("unexpected authentication or retry headers", response.Header())
					}
					var body struct {
						Error httperr.Error `json:"error"`
					}
					if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					got := body.Error
					if got.Code != test.code || got.Message != test.message || got.Type != test.kind ||
						got.RequestID != "request-error" || got.Param != nil || got.Details == nil || len(got.Details) != 0 {
						t.Fatalf("unexpected error envelope: %+v", got)
					}
				})
			}
		})
	}
}
