package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hylzz/long-gateway/config"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// CORS 每个请求读取一次只读配置快照，支持白名单策略热重载。
func CORS(current func() config.CORS) gin.HandlerFunc {
	all := allowAll()
	return func(c *gin.Context) {
		cfg := current()
		if cfg.Mode == "" || cfg.Mode == config.CORSModeAllowAll {
			all(c)
			return
		}
		origin := c.GetHeader("Origin")
		c.Writer.Header().Add("Vary", "Origin")
		wl := matchWhitelist(cfg.Whitelist, origin)
		if wl != nil {
			c.Header("Access-Control-Allow-Origin", wl.AllowOrigin)
			c.Header("Access-Control-Allow-Headers", wl.AllowHeaders)
			c.Header("Access-Control-Allow-Methods", wl.AllowMethods)
			c.Header("Access-Control-Expose-Headers", wl.ExposeHeaders)
			if wl.AllowCredentials {
				c.Header("Access-Control-Allow-Credentials", "true")
			}
		}
		if wl == nil && cfg.Mode == config.CORSModeStrictWhitelist && !(c.Request.Method == http.MethodGet && c.Request.URL.Path == "/health") {
			httperr.Respond(c, http.StatusForbidden, httperr.Error{
				Code: "cors_origin_denied", Message: "origin not allowed", Type: "request_error",
			})
			return
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func allowAll() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		c.Writer.Header().Add("Vary", "Origin")
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Headers", "Content-Type,Authorization,X-Request-Id")
		c.Header("Access-Control-Allow-Methods", "POST,GET,OPTIONS,DELETE,PUT,PATCH")
		c.Header("Access-Control-Expose-Headers", "Content-Length,Access-Control-Allow-Origin,Access-Control-Allow-Headers,Content-Type,X-Request-Id")
		c.Header("Access-Control-Allow-Credentials", "true")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func matchWhitelist(list []config.CORSWhitelist, origin string) *config.CORSWhitelist {
	for i := range list {
		if list[i].AllowOrigin == origin {
			return &list[i]
		}
	}
	return nil
}
