package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// APIHandler 解析 API 权限目录查询并输出响应；可见权限范围由目录查询服务决定。
type APIHandler struct {
	permissions *application.PermissionCatalog
}

// NewAPIHandler 接收权限目录查询服务；传入 nil 时使用不可用服务，合法请求返回 503。
func NewAPIHandler(service *application.PermissionCatalog) *APIHandler {
	if service == nil {
		service = application.NewPermissionCatalog(nil)
	}
	return &APIHandler{permissions: service}
}

// List 分页读取可见 API 权限目录。
func (h *APIHandler) List(c *gin.Context) {
	if err := checkQueryFields(c, "page", "page_size"); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	query, err := parsePageQuery(c)
	if err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.permissions.ListAPIs(c.Request.Context(), requestIdentity(c), query)
	respondResource(c, result, err, http.StatusOK)
}
