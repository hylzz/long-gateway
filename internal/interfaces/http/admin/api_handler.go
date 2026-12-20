package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// APIHandler 只处理API 权限目录的 HTTP 协议转换，不执行领域判断。
type APIHandler struct {
	permissions *application.PermissionCatalog
}

// NewAPIHandler 注入API 权限目录查询，不承担角色授权或菜单维护。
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
