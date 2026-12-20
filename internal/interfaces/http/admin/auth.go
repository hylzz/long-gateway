// Package admin 提供控制面认证接口和统一的在线认证中间件。
package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

const identityKey = "admin_identity"
const maxLoginBodyBytes = 4096

// Register 将登录和受保护的 profile 注册到控制面；探针由上层路由明确公开。
func Register(group *gin.RouterGroup, service *application.Service) {
	group.POST("/auth/login", func(c *gin.Context) { login(c, service) })
	protected := group.Group("")
	protected.Use(Authenticate(service))
	protected.GET("/auth/profile", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, c.MustGet(identityKey))
	})
}

// Authenticate 校验 Bearer 与在线身份；以后新增的受保护接口必须复用此中间件并另加 API/数据范围授权。
func Authenticate(service *application.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		fields := strings.Fields(c.GetHeader("Authorization"))
		if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || len(c.Request.Header.Values("Authorization")) != 1 {
			respondError(c, domain.ErrInvalid)
			return
		}
		identity, err := service.Authenticate(c.Request.Context(), fields[1])
		if err != nil {
			respondError(c, err)
			return
		}
		// 强制改密不阻断 profile；后续改密、退出是仅有的额外白名单。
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

func login(c *gin.Context, service *application.Service) {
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
	token, expires, err := service.Login(c.Request.Context(), input.Username, input.Password)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "token_type": "Bearer", "expires_at": expires})
}

func respondError(c *gin.Context, err error) {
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
