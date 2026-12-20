package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	application "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
)

// HandleManagement 将固定用例绑定为请求处理器；上层 router 负责显式注册及在线认证。
func HandleManagement(management *application.Management, operation domain.Operation) gin.HandlerFunc {
	return func(c *gin.Context) {
		command, err := managementCommand(c, operation)
		if err != nil {
			respondError(c, domain.ErrInput)
			return
		}
		actor := c.MustGet(identityKey).(domain.Identity)
		result, err := management.Execute(c.Request.Context(), actor, command)
		if err != nil {
			respondError(c, err)
			return
		}
		switch operation {
		case domain.CreateUser, domain.CreateRole, domain.CreateMenu:
			c.JSON(http.StatusCreated, result)
		case domain.DeleteUser, domain.DeleteRole, domain.DeleteMenu:
			c.Status(http.StatusNoContent)
		default:
			c.JSON(http.StatusOK, result)
		}
	}
}

func managementCommand(c *gin.Context, op domain.Operation) (domain.Command, error) {
	command := domain.Command{Operation: op, ID: c.Param("id"), RequestID: c.GetString(httperr.RequestIDKey), Page: 1, PageSize: 20}
	allowedQuery := map[string]bool{}
	if op == domain.ListUsers || op == domain.ListRoles || op == domain.ListAPIs {
		allowedQuery["page"], allowedQuery["page_size"] = true, true
		for key, target := range map[string]*int{"page": &command.Page, "page_size": &command.PageSize} {
			if raw, ok := c.GetQuery(key); ok {
				n, err := strconv.Atoi(raw)
				if err != nil {
					return command, err
				}
				*target = n
			}
		}
	}
	if op == domain.ListUsers {
		allowedQuery["tenant_id"], allowedQuery["org_id"] = true, true
		if value, ok := c.GetQuery("tenant_id"); ok {
			command.TenantID = &value
		}
		if value, ok := c.GetQuery("org_id"); ok {
			command.OrgID = &value
		}
	}
	if op == domain.DeleteRole || op == domain.DeleteUser || op == domain.DeleteMenu {
		allowedQuery["version"] = true
		version, err := strconv.ParseInt(c.Query("version"), 10, 64)
		if err != nil {
			return command, err
		}
		command.Version = version
	}
	for key, values := range c.Request.URL.Query() {
		if !allowedQuery[key] || len(values) != 1 {
			return command, domain.ErrInput
		}
	}
	switch op {
	case domain.CreateMenu:
		var input domain.NewMenu
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		command.NewMenu = &input
	case domain.UpdateMenu:
		var input struct {
			Version   int64           `json:"version"`
			ParentID  json.RawMessage `json:"parent_id"`
			Title     *string         `json:"title"`
			Route     json.RawMessage `json:"route"`
			SortOrder *int            `json:"sort_order"`
			Hidden    *bool           `json:"hidden"`
		}
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		patch := &domain.MenuChanges{ParentSet: len(input.ParentID) > 0, RouteSet: len(input.Route) > 0, Title: input.Title, SortOrder: input.SortOrder, Hidden: input.Hidden}
		if patch.ParentSet {
			if err := json.Unmarshal(input.ParentID, &patch.ParentID); err != nil {
				return command, err
			}
		}
		if patch.RouteSet {
			if err := json.Unmarshal(input.Route, &patch.Route); err != nil {
				return command, err
			}
		}
		command.MenuChanges, command.Version = patch, input.Version
	case domain.SetRoleMenus:
		var input struct {
			Version int64    `json:"version"`
			MenuIDs []string `json:"menu_ids"`
		}
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		command.Version, command.MenuIDs = input.Version, input.MenuIDs
	case domain.CreateUser:
		var input struct {
			domain.NewUser
			Password string `json:"password"`
		}
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		input.NewUser.Password = input.Password
		command.NewUser = &input.NewUser
	case domain.UpdateUser:
		var input struct {
			domain.UserChanges
			Version int64 `json:"version"`
		}
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		command.UserChanges = &input.UserChanges
		command.Version = input.Version
	case domain.CreateRole:
		var input domain.NewRole
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		command.NewRole = &input
	case domain.UpdateRole:
		var input struct {
			Version       int64           `json:"version"`
			Name          *string         `json:"name"`
			ParentID      json.RawMessage `json:"parent_id"`
			Delegatable   *bool           `json:"delegatable"`
			DefaultRouter *string         `json:"default_router"`
		}
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		patch := &domain.RoleChanges{Name: input.Name, Delegatable: input.Delegatable, DefaultRouter: input.DefaultRouter, ParentSet: len(input.ParentID) > 0}
		if patch.ParentSet {
			if err := json.Unmarshal(input.ParentID, &patch.ParentID); err != nil {
				return command, err
			}
		}
		command.RoleChanges, command.Version = patch, input.Version
	case domain.SetPermissions:
		var input struct {
			Version       int64    `json:"version"`
			PermissionIDs []string `json:"permission_ids"`
		}
		if err := decodeManagement(c, &input); err != nil {
			return command, err
		}
		command.Version, command.PermissionIDs = input.Version, input.PermissionIDs
	}
	return command, nil
}

func decodeManagement(c *gin.Context, value any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return domain.ErrInput
	}
	return nil
}
