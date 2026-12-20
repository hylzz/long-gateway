package http

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
	adminapp "github.com/hylzz/long-gateway/internal/application/admin"
	domain "github.com/hylzz/long-gateway/internal/domain/admin"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/handler"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
	"github.com/hylzz/long-gateway/internal/interfaces/http/middleware"
)

// RouterParams 声明路由依赖；CORSConfig 返回只读快照，省略时使用启动配置。
type RouterParams struct {
	fx.In

	AuthHandler *adminhttp.AuthHandler // 由 HTTPModule 注入；依赖关闭时仍保留拒绝访问的处理器。
	Config      *config.Server         // 只读启动配置，运行期间不原地修改。
	Logger      *zap.Logger            // 请求日志与异常日志的输出器。
	CORSConfig  func() config.CORS     `optional:"true"` // 返回当前只读 CORS 快照；允许省略。
	Management  *adminapp.Management   `optional:"true"` // 账号/角色管理，关闭依赖时拒绝放行。
	Admin       *adminapp.Service      `optional:"true"` // 依赖关闭时为空，认证接口仍拒绝放行。
}

// NewRouter 装配数据面、控制面路由及统一错误响应。
func NewRouter(p RouterParams) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(middleware.RequestMeta())
	r.Use(middleware.Recovery(p.Logger))
	r.Use(middleware.AccessLog(p.Logger))
	r.HandleMethodNotAllowed = true
	r.NoRoute(func(c *gin.Context) {
		httperr.Respond(c, http.StatusNotFound, httperr.Error{
			Code: "not_found", Message: "route not found", Type: "request_error",
		})
	})
	r.NoMethod(func(c *gin.Context) {
		httperr.Respond(c, http.StatusMethodNotAllowed, httperr.Error{
			Code: "method_not_allowed", Message: "method not allowed", Type: "request_error",
		})
	})

	// 顶层健康检查供探针调用，不受控制面 CORS 策略限制。
	r.GET("/health", handler.Health)

	// 数据面按前缀分组，后续单独挂载 Key 鉴权。
	v1 := r.Group("/v1")
	{
		v1.GET("/health", handler.Health)
	}

	// 控制面只读取当前请求对应的配置快照，不修改共享配置。
	corsConfig := p.CORSConfig
	if corsConfig == nil {
		corsConfig = func() config.CORS { return p.Config.Cors }
	}
	admin := r.Group("/admin/v1")
	admin.Use(middleware.CORS(corsConfig))
	{
		admin.GET("/ping", handler.Ping)

		{
			auth := admin.Group("/auth")
			auth.POST("/login", p.AuthHandler.Login)
			// 退出独立验签，不要求 sid 存在，保留重复退出的幂等语义。
			auth.POST("/logout", p.AuthHandler.Logout)
			authenticated := auth.Group("", adminhttp.Authenticate(p.Admin))
			authenticated.GET("/profile", p.AuthHandler.Profile)
			authenticated.PUT("/password", p.AuthHandler.ChangePassword)
		}

		// 业务路由共享在线认证；API 权限和数据范围仍在管理事务内检查。
		protected := admin.Group("", adminhttp.Authenticate(p.Admin))
		{
			users := protected.Group("/admin-users")
			users.GET("", adminhttp.HandleManagement(p.Management, domain.ListUsers))
			users.POST("", adminhttp.HandleManagement(p.Management, domain.CreateUser))
			users.GET("/:id", adminhttp.HandleManagement(p.Management, domain.GetUser))
			users.PATCH("/:id", adminhttp.HandleManagement(p.Management, domain.UpdateUser))
			users.DELETE("/:id", adminhttp.HandleManagement(p.Management, domain.DeleteUser))
		}
		{
			roles := protected.Group("/roles")
			roles.GET("", adminhttp.HandleManagement(p.Management, domain.ListRoles))
			roles.POST("", adminhttp.HandleManagement(p.Management, domain.CreateRole))
			roles.GET("/:id", adminhttp.HandleManagement(p.Management, domain.GetRole))
			roles.PATCH("/:id", adminhttp.HandleManagement(p.Management, domain.UpdateRole))
			roles.DELETE("/:id", adminhttp.HandleManagement(p.Management, domain.DeleteRole))
			roles.GET("/:id/permissions", adminhttp.HandleManagement(p.Management, domain.GetPermissions))
			roles.POST("/:id/permissions", adminhttp.HandleManagement(p.Management, domain.SetPermissions))
			roles.GET("/:id/menus", adminhttp.HandleManagement(p.Management, domain.GetRoleMenus))
			roles.POST("/:id/menus", adminhttp.HandleManagement(p.Management, domain.SetRoleMenus))
		}
		{
			menus := protected.Group("/menus")
			menus.GET("", adminhttp.HandleManagement(p.Management, domain.ListMenus))
			menus.GET("/current", adminhttp.HandleManagement(p.Management, domain.CurrentMenus))
			menus.GET("/:id", adminhttp.HandleManagement(p.Management, domain.GetMenu))
			menus.POST("", adminhttp.HandleManagement(p.Management, domain.CreateMenu))
			menus.PATCH("/:id", adminhttp.HandleManagement(p.Management, domain.UpdateMenu))
			menus.DELETE("/:id", adminhttp.HandleManagement(p.Management, domain.DeleteMenu))
		}
		{
			apis := protected.Group("/apis")
			apis.GET("", adminhttp.HandleManagement(p.Management, domain.ListAPIs))
		}
	}
	return r
}
