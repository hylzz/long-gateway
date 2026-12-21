package middleware

import (
	"runtime/debug"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// Recovery 捕获请求处理中的 panic，记录调用栈并返回统一格式的 500 响应。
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
