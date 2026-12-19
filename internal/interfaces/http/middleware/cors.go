package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/hylzz/long-gateway/config"
)

// CORS returns a middleware driven by the cors config mode:
// "allow-all" (default) | "whitelist" | "strict-whitelist".
func CORS(cfg *config.CORS) gin.HandlerFunc {
	mode := cfg.Mode
	if mode == "" {
		mode = "allow-all"
	}
	if mode == "allow-all" {
		return allowAll()
	}
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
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
		if wl == nil && mode == "strict-whitelist" && !(c.Request.Method == http.MethodGet && c.Request.URL.Path == "/health") {
			c.AbortWithStatus(http.StatusForbidden)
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
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Headers", "Content-Type,Authorization,X-Request-Id")
		c.Header("Access-Control-Allow-Methods", "POST,GET,OPTIONS,DELETE,PUT")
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
