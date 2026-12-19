package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// RequestMeta injects a request id into the request context and response header.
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

// saneID rejects empty or absurdly long header values.
func saneID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	return true
}
