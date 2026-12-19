package httperr

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Error 描述可公开给调用方的错误，不应包含底层异常或敏感配置。
type Error struct {
	Code      string         `json:"code"`       // 稳定的机器错误码，供客户端分支处理。
	Message   string         `json:"message"`    // 可公开的错误说明，不包含内部异常。
	Type      string         `json:"type"`       // 请求错误或服务端错误等协议分类。
	Param     any            `json:"param"`      // 关联的请求参数；不适用时为 null。
	RequestID string         `json:"request_id"` // 与响应头一致的请求标识。
	Details   map[string]any `json:"details"`    // 额外的公开上下文；没有内容时输出空对象。
}

type envelope struct {
	Error Error `json:"error"`
}

// Respond 输出统一错误响应并终止后续处理。
func Respond(c *gin.Context, status int, e Error) {
	if e.RequestID == "" {
		if v, ok := c.Get(RequestIDKey); ok {
			if s, ok := v.(string); ok {
				e.RequestID = s
			}
		}
	}
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	c.AbortWithStatusJSON(status, envelope{Error: e})
}

// Internal 输出不包含内部诊断信息的 500 响应。
func Internal(c *gin.Context, msg string) {
	Respond(c, http.StatusInternalServerError, Error{
		Code:    "internal_error",
		Message: msg,
		Type:    "server_error",
	})
}

// BadRequest 输出请求格式错误的 400 响应。
func BadRequest(c *gin.Context, msg string) {
	Respond(c, http.StatusBadRequest, Error{
		Code:    "invalid_request",
		Message: msg,
		Type:    "request_error",
	})
}

// RequestIDKey 是 Gin 上下文中的请求标识键。
const RequestIDKey = "request_id"
