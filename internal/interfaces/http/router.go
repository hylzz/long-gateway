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
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
	"github.com/hylzz/long-gateway/internal/interfaces/http/middleware"
)

// RouterParams 声明路由依赖；CORSConfig 返回只读快照，省略时使用启动配置。
type RouterParams struct {
	fx.In

	UserHandler *adminhttp.UserHandler // Fx 注入账号处理器。
	RoleHandler *adminhttp.RoleHandler // Fx 注入角色及授权处理器。
	MenuHandler *adminhttp.MenuHandler // Fx 注入菜单处理器。
	APIHandler  *adminhttp.APIHandler  // Fx 注入权限目录处理器。
	AuthHandler *adminhttp.AuthHandler // 由 HTTPModule 注入；依赖关闭时仍保留拒绝访问的处理器。
	Config      *config.Server         // 只读启动配置，运行期间不原地修改。
	Logger      *zap.Logger            // 请求日志与异常日志的输出器。
	CORSConfig  func() config.CORS     `optional:"true"` // 返回当前只读 CORS 快照；允许省略。
	Admin       *adminapp.AuthService  `optional:"true"` // 依赖关闭时为空，认证接口仍拒绝放行。
}

// NewRouter 注册探针、数据面和控制面路由，并安装认证、跨域、日志与统一错误响应处理。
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
	r.GET("/health", health)

	// 数据面按前缀分组，后续单独挂载 Key 鉴权。
	v1 := r.Group("/v1")
	{
		v1.GET("/health", health)
	}

	// 控制面只读取当前请求对应的配置快照，不修改共享配置。
	corsConfig := p.CORSConfig
	if corsConfig == nil {
		corsConfig = func() config.CORS { return p.Config.Cors }
	}
	admin := r.Group("/admin/v1")
	admin.Use(middleware.CORS(corsConfig))
	{
		admin.GET("/ping", ping)

		{
			auth := admin.Group("/auth")
			auth.POST("/login", p.AuthHandler.Login)
			// 退出独立验签，不要求 sid 存在，保留重复退出的幂等语义。
			auth.POST("/logout", p.AuthHandler.Logout)
			auth.GET("/profile", adminhttp.Authenticate(p.Admin, domain.AccessProfile), p.AuthHandler.Profile)
			auth.PUT("/password", adminhttp.Authenticate(p.Admin, domain.AccessPassword), p.AuthHandler.ChangePassword)
		}

		// 以下业务路由先验证登录身份；具体 API 权限和数据范围由对应服务在数据库事务内检查。
		protected := admin.Group("", adminhttp.Authenticate(p.Admin, domain.AccessManagement))
		{
			users := protected.Group("/admin-users")
			users.GET("", p.UserHandler.List)
			users.POST("", p.UserHandler.Create)
			users.GET("/:id", p.UserHandler.Get)
			users.PATCH("/:id", p.UserHandler.Update)
			users.DELETE("/:id", p.UserHandler.Delete)
		}
		{
			roles := protected.Group("/roles")
			roles.GET("", p.RoleHandler.List)
			roles.POST("", p.RoleHandler.Create)
			roles.GET("/:id", p.RoleHandler.Get)
			roles.PATCH("/:id", p.RoleHandler.Update)
			roles.DELETE("/:id", p.RoleHandler.Delete)
			roles.GET("/:id/permissions", p.RoleHandler.GetPermissions)
			roles.POST("/:id/permissions", p.RoleHandler.SetPermissions)
			roles.GET("/:id/menus", p.RoleHandler.GetMenus)
			roles.POST("/:id/menus", p.RoleHandler.SetMenus)
		}
		{
			menus := protected.Group("/menus")
			menus.GET("", p.MenuHandler.List)
			menus.GET("/current", p.MenuHandler.Current)
			menus.GET("/:id", p.MenuHandler.Get)
			menus.POST("", p.MenuHandler.Create)
			menus.PATCH("/:id", p.MenuHandler.Update)
			menus.DELETE("/:id", p.MenuHandler.Delete)
		}
		{
			apis := protected.Group("/apis")
			apis.GET("", p.APIHandler.List)
		}
	}
	return r
}
