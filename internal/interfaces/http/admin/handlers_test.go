package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

func TestResourceHandlersRejectMalformedRequests(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		handler gin.HandlerFunc
		status  int
	}{
		{"unknown menu field", http.MethodPost, "/resource", `{"unknown":true}`, NewMenuHandler(nil).Create, http.StatusBadRequest},
		{"multiple JSON values", http.MethodPost, "/resource", `{} {}`, NewMenuHandler(nil).Create, http.StatusBadRequest},
		{"write query rejected", http.MethodPost, "/resource?extra=1", `{}`, NewMenuHandler(nil).Create, http.StatusBadRequest},
		{"invalid parent type", http.MethodPatch, "/resource", `{"version":1,"parent_id":42}`, NewMenuHandler(nil).Update, http.StatusBadRequest},
		{"invalid route type", http.MethodPatch, "/resource", `{"version":1,"route":[]}`, NewMenuHandler(nil).Update, http.StatusBadRequest},
		{"duplicate page", http.MethodGet, "/resource?page=1&page=2", "", NewUserHandler(nil).List, http.StatusBadRequest},
		{"invalid page type", http.MethodGet, "/resource?page=one", "", NewRoleHandler(nil).List, http.StatusBadRequest},
		{"unknown API query", http.MethodGet, "/resource?unknown=1", "", NewAPIHandler(nil).List, http.StatusBadRequest},
		{"missing delete version", http.MethodDelete, "/resource", "", NewMenuHandler(nil).Delete, http.StatusBadRequest},
		{"duplicate version", http.MethodDelete, "/resource?version=1&version=2", "", NewUserHandler(nil).Delete, http.StatusBadRequest},
		{"valid menu reaches use case", http.MethodPost, "/resource", `{"code":"settings","title":"设置"}`, NewMenuHandler(nil).Create, http.StatusServiceUnavailable},
		{"explicit null reaches use case", http.MethodPatch, "/resource", `{"version":1,"parent_id":null,"route":null}`, NewMenuHandler(nil).Update, http.StatusServiceUnavailable},
		{"valid user query reaches use case", http.MethodGet, "/resource?page=1", "", NewUserHandler(nil).List, http.StatusServiceUnavailable},
		{"valid role query reaches use case", http.MethodGet, "/resource", "", NewRoleHandler(nil).List, http.StatusServiceUnavailable},
		{"valid API query reaches use case", http.MethodGet, "/resource", "", NewAPIHandler(nil).List, http.StatusServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Set(identityKey, domain.Identity{})
				c.Next()
			})
			engine.Handle(test.method, "/resource", test.handler)
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body.String())
			}
		})
	}
}
