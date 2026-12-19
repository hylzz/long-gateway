package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Health responds 200 {"status":"ok"} for liveness probes.
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Ping responds 200 {"pong":true} for control-plane group verification.
func Ping(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"pong": true})
}
