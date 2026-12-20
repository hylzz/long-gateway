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
	service *application.AuthService
}

// NewAuthHandler 注入认证服务；服务关闭时仍由用例拒绝访问。
func NewAuthHandler(service *application.AuthService) *AuthHandler {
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
func Authenticate(service *application.AuthService, action domain.AuthAction) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		token, ok := bearer(c)
		if !ok {
			return
		}
		identity, renewed, expires, err := service.AuthenticateAccess(c.Request.Context(), token, action)
		if renewed != "" {
			c.Header("X-New-Token", renewed)
			c.Header("X-New-Expires-At", expires.Format(time.RFC3339))
		}
		if err != nil {
			respondError(c, err)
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
