package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
)

// UserHandler 解析账号管理请求并输出响应；权限、数据范围和账号状态由账号服务检查。
type UserHandler struct{ users *application.UserService }

// NewUserHandler 接收账号服务；传入 nil 时使用不可用服务，合法请求返回 503。
func NewUserHandler(service *application.UserService) *UserHandler {
	if service == nil {
		service = application.NewUserService(nil, nil)
	}
	return &UserHandler{users: service}
}

// List 分页读取当前范围内的账号。
func (h *UserHandler) List(c *gin.Context) {
	if err := checkQueryFields(c, "page", "page_size", "tenant_id", "org_id"); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	page, err := parsePageQuery(c)
	if err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	query := domain.UserQuery{PageQuery: page}
	if value, ok := c.GetQuery("tenant_id"); ok {
		query.TenantID = &value
	}
	if value, ok := c.GetQuery("org_id"); ok {
		query.OrgID = &value
	}
	result, err := h.users.ListUsers(c.Request.Context(), requestIdentity(c), query)
	respondResource(c, result, err, http.StatusOK)
}

// Get 读取单个账号。
func (h *UserHandler) Get(c *gin.Context) {
	if err := checkQueryFields(c); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.users.GetUser(c.Request.Context(), requestIdentity(c), c.Param("id"))
	respondResource(c, result, err, http.StatusOK)
}

// Create 解析创建账号请求。
func (h *UserHandler) Create(c *gin.Context) {
	var input struct {
		domain.NewUser
		Password string `json:"password"`
	}
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	input.NewUser.Password = input.Password
	result, err := h.users.CreateUser(c.Request.Context(), requestIdentity(c), input.NewUser, requestID(c))
	respondResource(c, result, err, http.StatusCreated)
}

// Update 解析账号部分修改请求。
func (h *UserHandler) Update(c *gin.Context) {
	var input struct {
		domain.UserChanges
		Version int64 `json:"version"`
	}
	if err := decodeRequest(c, &input); err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	result, err := h.users.UpdateUser(c.Request.Context(), requestIdentity(c), c.Param("id"), input.Version, input.UserChanges, requestID(c))
	respondResource(c, result, err, http.StatusOK)
}

// Delete 按版本软删除账号。
func (h *UserHandler) Delete(c *gin.Context) {
	version, err := parseVersion(c)
	if err != nil {
		respondError(c, domain.ErrInput)
		return
	}
	err = h.users.DeleteUser(c.Request.Context(), requestIdentity(c), c.Param("id"), version, requestID(c))
	respondResource(c, nil, err, http.StatusNoContent)
}
