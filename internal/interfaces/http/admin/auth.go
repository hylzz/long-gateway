// Package admin 提供控制面认证接口和统一的在线认证中间件。
package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

const identityKey = "admin_identity"
const maxLoginBodyBytes = 4096

// AuthHandler 处理认证请求；路由分组及中间件由上层 router 显式配置。
type AuthHandler struct {
	service *application.Service
}

// NewAuthHandler 注入认证服务；服务关闭时仍由用例拒绝访问。
func NewAuthHandler(service *application.Service) *AuthHandler {
	return &AuthHandler{service: service}
}

// Logout 独立验签而不要求 sid 存在，使相同有效 JWT 的重复退出保持幂等。
func (h *AuthHandler) Logout(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	token, ok := bearer(c)
	if !ok {
		return
	}
	if err := h.service.Logout(c.Request.Context(), token); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Profile 返回认证中间件读取的当前身份，不依赖 JWT 中的旧角色。
func (h *AuthHandler) Profile(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, c.MustGet(identityKey))
}

// Authenticate 校验 Bearer 与在线身份；以后新增的受保护接口必须复用此中间件并另加 API/数据范围授权。
func Authenticate(service *application.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		token, ok := bearer(c)
		if !ok {
			return
		}
		// 改密不续签，避免响应携带一枚刚被自己作废的 JWT。
		var identity domain.Identity
		var err error
		if c.FullPath() == "/admin/v1/auth/password" {
			identity, err = service.Authenticate(c.Request.Context(), token)
		} else {
			var renewed string
			var expires time.Time
			identity, renewed, expires, err = service.AuthenticateAndRenew(c.Request.Context(), token)
			if err == nil && renewed != "" {
				c.Header("X-New-Token", renewed)
				c.Header("X-New-Expires-At", expires.Format(time.RFC3339))
			}
		}
		if err != nil {
			respondError(c, err)
			return
		}
		// 强制改密仅允许身份、改密及退出操作。
		if identity.MustChangePassword && c.FullPath() != "/admin/v1/auth/profile" &&
			c.FullPath() != "/admin/v1/auth/password" && c.FullPath() != "/admin/v1/auth/logout" {
			httperr.Respond(c, http.StatusForbidden, httperr.Error{
				Code: "password_change_required", Message: "password change required", Type: "authentication_error"})
			return
		}
		c.Set(identityKey, identity)
		c.Next()
	}
}

// Login 验证账号密码并签发在线会话令牌。
func (h *AuthHandler) Login(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBodyBytes)
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		httperr.BadRequest(c, "invalid login request")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httperr.BadRequest(c, "invalid login request")
		return
	}
	token, expires, err := h.service.Login(c.Request.Context(), input.Username, input.Password)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "token_type": "Bearer", "expires_at": expires})
}

func bearer(c *gin.Context) (string, bool) {
	fields := strings.Fields(c.GetHeader("Authorization"))
	if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || len(c.Request.Header.Values("Authorization")) != 1 {
		respondError(c, domain.ErrInvalid)
		return "", false
	}
	return fields[1], true
}

// ChangePassword 验证旧密码并更新凭证，使原有会话失效。
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	var input struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLoginBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		httperr.BadRequest(c, "invalid password request")
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httperr.BadRequest(c, "invalid password request")
		return
	}
	token, ok := bearer(c)
	if !ok {
		return
	}
	if err := h.service.ChangePassword(c.Request.Context(), token, input.OldPassword, input.NewPassword, c.GetString(httperr.RequestIDKey)); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func respondError(c *gin.Context, err error) {
	for _, failure := range []struct {
		cause         error
		status        int
		code, message string
	}{
		{domain.ErrInput, http.StatusBadRequest, "invalid_request", "invalid admin request"},
		{domain.ErrForbidden, http.StatusForbidden, "admin_permission_denied", "admin permission denied"},
		{domain.ErrNotFound, http.StatusNotFound, "admin_resource_not_found", "admin resource not found"},
		{domain.ErrConflict, http.StatusConflict, "admin_resource_conflict", "admin resource conflict"},
	} {
		if errors.Is(err, failure.cause) {
			httperr.Respond(c, failure.status, httperr.Error{Code: failure.code, Message: failure.message, Type: "request_error"})
			return
		}
	}

	if errors.Is(err, domain.ErrPassword) {
		httperr.BadRequest(c, "invalid password change")
		return
	}
	if errors.Is(err, domain.ErrInvalid) {
		c.Header("WWW-Authenticate", "Bearer")
		httperr.Respond(c, http.StatusUnauthorized, httperr.Error{
			Code: "invalid_admin_token", Message: "invalid admin credentials", Type: "authentication_error"})
		return
	}
	if errors.Is(err, domain.ErrBusy) {
		c.Header("Retry-After", "1")
		httperr.Respond(c, http.StatusTooManyRequests, httperr.Error{
			Code: "admin_login_busy", Message: "login temporarily busy", Type: "rate_limit_error"})
		return
	}
	httperr.Respond(c, http.StatusServiceUnavailable, httperr.Error{
		Code: "admin_auth_unavailable", Message: "admin authentication unavailable", Type: "server_error"})
}
