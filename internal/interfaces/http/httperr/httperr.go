package httperr

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Error is the unified error envelope (PRD §7.5).
type Error struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Type      string         `json:"type"`
	Param     any            `json:"param"`
	RequestID string         `json:"request_id"`
	Details   map[string]any `json:"details"`
}

type envelope struct {
	Error Error `json:"error"`
}

// Respond writes a JSON error response and aborts the request chain.
func Respond(c *gin.Context, status int, e Error) {
	if e.RequestID == "" {
		if v, ok := c.Get(RequestIDKey); ok {
			if s, ok := v.(string); ok {
				e.RequestID = s
			}
		}
	}
	c.AbortWithStatusJSON(status, envelope{Error: e})
}

// Internal writes a generic 500 error.
func Internal(c *gin.Context, msg string) {
	Respond(c, http.StatusInternalServerError, Error{
		Code:    "internal_error",
		Message: msg,
		Type:    "server_error",
	})
}

// BadRequest writes a 400 error.
func BadRequest(c *gin.Context, msg string) {
	Respond(c, http.StatusBadRequest, Error{
		Code:    "invalid_request_error",
		Message: msg,
		Type:    "request_error",
	})
}

// RequestIDKey is the gin context key for the request id.
const RequestIDKey = "request_id"
