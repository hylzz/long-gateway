package http

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// health 返回存活探针结果，不代表数据库或缓存已就绪。
func health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ping 返回控制面路由的连通性探针结果，不执行业务认证。
func ping(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"pong": true})
}
