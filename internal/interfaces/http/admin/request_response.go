package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// requestIdentity 读取已由认证中间件验证的当前身份。
func requestIdentity(c *gin.Context) domain.Identity { return c.MustGet(identityKey).(domain.Identity) }
func requestID(c *gin.Context) string                { return c.GetString(httperr.RequestIDKey) }

func respondResource(c *gin.Context, result any, err error, status int) {
	if err != nil {
		respondError(c, err)
		return
	}
	if status == http.StatusNoContent {
		c.Status(status)
		return
	}
	c.JSON(status, result)
}

// respondError 统一映射控制面错误；匹配顺序同时决定复合错误的响应优先级。
func respondError(c *gin.Context, err error) {
	var status int
	var response httperr.Error
	switch {
	case errors.Is(err, domain.ErrPasswordRequired):
		status = http.StatusForbidden
		response = httperr.Error{Code: "password_change_required", Message: "password change required", Type: "authentication_error"}
	case errors.Is(err, domain.ErrInput):
		status = http.StatusBadRequest
		response = httperr.Error{Code: "invalid_request", Message: "invalid admin request", Type: "request_error"}
	case errors.Is(err, domain.ErrForbidden):
		status = http.StatusForbidden
		response = httperr.Error{Code: "admin_permission_denied", Message: "admin permission denied", Type: "request_error"}
	case errors.Is(err, domain.ErrNotFound):
		status = http.StatusNotFound
		response = httperr.Error{Code: "admin_resource_not_found", Message: "admin resource not found", Type: "request_error"}
	case errors.Is(err, domain.ErrConflict):
		status = http.StatusConflict
		response = httperr.Error{Code: "admin_resource_conflict", Message: "admin resource conflict", Type: "request_error"}
	case errors.Is(err, domain.ErrPassword):
		status = http.StatusBadRequest
		response = httperr.Error{Code: "invalid_request", Message: "invalid password change", Type: "request_error"}
	case errors.Is(err, domain.ErrInvalid):
		status = http.StatusUnauthorized
		response = httperr.Error{Code: "invalid_admin_token", Message: "invalid admin credentials", Type: "authentication_error"}
		c.Header("WWW-Authenticate", "Bearer")
	case errors.Is(err, domain.ErrBusy):
		status = http.StatusTooManyRequests
		response = httperr.Error{Code: "admin_login_busy", Message: "login temporarily busy", Type: "rate_limit_error"}
		c.Header("Retry-After", "1")
	default:
		// 未知错误与依赖不可用使用同一安全响应，不能暴露底层错误正文。
		status = http.StatusServiceUnavailable
		response = httperr.Error{Code: "admin_auth_unavailable", Message: "admin authentication unavailable", Type: "server_error"}
	}
	httperr.Respond(c, status, response)
}

func checkQueryFields(c *gin.Context, allowed ...string) error {
	keys := map[string]bool{}
	for _, key := range allowed {
		keys[key] = true
	}
	for key, values := range c.Request.URL.Query() {
		if !keys[key] || len(values) != 1 {
			return domain.ErrInput
		}
	}
	return nil
}
func parsePageQuery(c *gin.Context) (domain.PageQuery, error) {
	query := domain.PageQuery{Page: 1, PageSize: 20}
	for key, target := range map[string]*int{"page": &query.Page, "page_size": &query.PageSize} {
		if value, ok := c.GetQuery(key); ok {
			n, err := strconv.Atoi(value)
			if err != nil {
				return query, domain.ErrInput
			}
			*target = n
		}
	}
	return query, nil
}
func parseVersion(c *gin.Context) (int64, error) {
	if err := checkQueryFields(c, "version"); err != nil {
		return 0, err
	}
	version, err := strconv.ParseInt(c.Query("version"), 10, 64)
	if err != nil {
		return 0, domain.ErrInput
	}
	return version, nil
}
func decodeRequest(c *gin.Context, value any) error {
	if err := checkQueryFields(c); err != nil {
		return err
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return domain.ErrInput
	}
	return nil
}
