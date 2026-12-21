package admin

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// MenuHandler 解析菜单请求并输出响应；权限和菜单树是否合法由菜单服务检查。
type MenuHandler struct{ menus *application.MenuService }

// NewMenuHandler 接收菜单服务；传入 nil 时使用不可用服务，合法请求返回 503。
func NewMenuHandler(service *application.MenuService) *MenuHandler {
	if service == nil {
		service = application.NewMenuService(nil)
	}
	return &MenuHandler{menus: service}
}

// List 读取完整管理菜单树。
func (h *MenuHandler) List(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.menus.ListMenus(c.Request.Context(), requestIdentity(c))
	respondResource(c, result, err, http.StatusOK)
}

// Current 读取当前账号导航。
func (h *MenuHandler) Current(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.menus.CurrentMenus(c.Request.Context(), requestIdentity(c))
	respondResource(c, result, err, http.StatusOK)
}

// Get 读取单个菜单。
func (h *MenuHandler) Get(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.menus.GetMenu(c.Request.Context(), requestIdentity(c), c.Param("id"))
	respondResource(c, result, err, http.StatusOK)
}

// Create 解析菜单创建请求。
func (h *MenuHandler) Create(c *gin.Context) {
	var input domain.NewMenu
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.menus.CreateMenu(c.Request.Context(), requestIdentity(c), input, requestID(c))
	respondResource(c, result, err, http.StatusCreated)
}

// Update 解析菜单修改请求；区分未提供字段与显式 null，未提供时保持原值，null 用于清除父菜单或路由。
func (h *MenuHandler) Update(c *gin.Context) {
	var input struct {
		Version   int64           `json:"version"`
		ParentID  json.RawMessage `json:"parent_id"`
		Title     *string         `json:"title"`
		Route     json.RawMessage `json:"route"`
		SortOrder *int            `json:"sort_order"`
		Hidden    *bool           `json:"hidden"`
	}
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	patch := domain.MenuChanges{ParentSet: len(input.ParentID) > 0, RouteSet: len(input.Route) > 0, Title: input.Title, SortOrder: input.SortOrder, Hidden: input.Hidden}
	if patch.ParentSet {
		if err := json.Unmarshal(input.ParentID, &patch.ParentID); err != nil {
			respondError(c, domain.ErrInput)
			return
		}
	}
	if patch.RouteSet {
		if err := json.Unmarshal(input.Route, &patch.Route); err != nil {
			respondError(c, domain.ErrInput)
			return
		}
	}
	result, err := h.menus.UpdateMenu(c.Request.Context(), requestIdentity(c), c.Param("id"), input.Version, patch, requestID(c))
	respondResource(c, result, err, http.StatusOK)
}

// Delete 按版本删除菜单。
func (h *MenuHandler) Delete(c *gin.Context) {
	version, err := parseVersion(c)
	if err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	err = h.menus.DeleteMenu(c.Request.Context(), requestIdentity(c), c.Param("id"), version, requestID(c))
	respondResource(c, nil, err, http.StatusNoContent)
}
