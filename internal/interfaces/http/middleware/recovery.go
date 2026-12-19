package middleware

import (
	"runtime/debug"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// Recovery catches panics, logs the stack, and returns a 500 error envelope.
func Recovery(logger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("panic recovered",
					zap.Any("recover", r),
					zap.ByteString("stack", debug.Stack()),
				)
				if !c.Writer.Written() {
					httperr.Internal(c, "internal server error")
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}
