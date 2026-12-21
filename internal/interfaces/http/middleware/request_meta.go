package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// RequestMeta 将请求标识写入上下文及 X-Request-Id 响应头；未提供或长度不合法时生成新标识。
func RequestMeta() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := c.GetHeader("X-Request-Id")
		if !saneID(reqID) {
			reqID = uuid.NewString()
		}
		c.Set(httperr.RequestIDKey, reqID)
		c.Header("X-Request-Id", reqID)
		c.Next()
	}
}

// saneID 只接受长度为 1–128 字节的请求标识。
func saneID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	return true
}
