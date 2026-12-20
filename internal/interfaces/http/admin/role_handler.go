package admin

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// RoleHandler 只处理角色及授权的 HTTP 协议转换，不执行领域判断。
type RoleHandler struct{ roles *application.RoleService }

// NewRoleHandler 注入角色维护及角色的 API 权限、菜单授权。
func NewRoleHandler(service *application.RoleService) *RoleHandler {
	if service == nil {
		service = application.NewRoleService(nil)
	}
	return &RoleHandler{roles: service}
}

// List 分页读取可见角色。
func (h *RoleHandler) List(c *gin.Context) {
	if err := checkQueryFields(c, "page", "page_size"); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	query, err := parsePageQuery(c)
	if err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.ListRoles(c.Request.Context(), requestIdentity(c), query)
	respondResource(c, result, err, http.StatusOK)
}

// Get 读取角色详情。
func (h *RoleHandler) Get(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.GetRole(c.Request.Context(), requestIdentity(c), c.Param("id"))
	respondResource(c, result, err, http.StatusOK)
}

// Create 解析创建角色请求。
func (h *RoleHandler) Create(c *gin.Context) {
	var input domain.NewRole
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.CreateRole(c.Request.Context(), requestIdentity(c), input, requestID(c))
	respondResource(c, result, err, http.StatusCreated)
}

// Update 解析角色修改请求并保留父节点缺失语义。
func (h *RoleHandler) Update(c *gin.Context) {
	var input struct {
		Version       int64           `json:"version"`
		Name          *string         `json:"name"`
		ParentID      json.RawMessage `json:"parent_id"`
		Delegatable   *bool           `json:"delegatable"`
		DefaultRouter *string         `json:"default_router"`
	}
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	patch := domain.RoleChanges{Name: input.Name, ParentSet: len(input.ParentID) > 0, Delegatable: input.Delegatable, DefaultRouter: input.DefaultRouter}
	if patch.ParentSet {
		if err := json.Unmarshal(input.ParentID, &patch.ParentID); err != nil {
			respondError(c, domain.ErrInput)
			return
		}
	}
	result, err := h.roles.UpdateRole(c.Request.Context(), requestIdentity(c), c.Param("id"), input.Version, patch, requestID(c))
	respondResource(c, result, err, http.StatusOK)
}

// Delete 按版本删除角色。
func (h *RoleHandler) Delete(c *gin.Context) {
	version, err := parseVersion(c)
	if err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	err = h.roles.DeleteRole(c.Request.Context(), requestIdentity(c), c.Param("id"), version, requestID(c))
	respondResource(c, nil, err, http.StatusNoContent)
}

// GetPermissions 读取角色直接和继承 API 权限。
func (h *RoleHandler) GetPermissions(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.GetPermissions(c.Request.Context(), requestIdentity(c), c.Param("id"))
	respondResource(c, result, err, http.StatusOK)
}

// SetPermissions 解析整组 API 授权替换请求。
func (h *RoleHandler) SetPermissions(c *gin.Context) {
	var input struct {
		Version int64    `json:"version"`
		IDs     []string `json:"permission_ids"`
	}
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.SetPermissions(c.Request.Context(), requestIdentity(c), c.Param("id"), input.Version, input.IDs, requestID(c))
	respondResource(c, result, err, http.StatusOK)
}

// GetMenus 读取角色直接和继承菜单。
func (h *RoleHandler) GetMenus(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.GetRoleMenus(c.Request.Context(), requestIdentity(c), c.Param("id"))
	respondResource(c, result, err, http.StatusOK)
}

// SetMenus 解析整组菜单授权替换请求。
func (h *RoleHandler) SetMenus(c *gin.Context) {
	var input struct {
		Version int64    `json:"version"`
		IDs     []string `json:"menu_ids"`
	}
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.roles.SetRoleMenus(c.Request.Context(), requestIdentity(c), c.Param("id"), input.Version, input.IDs, requestID(c))
	respondResource(c, result, err, http.StatusOK)
}
