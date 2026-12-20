package http

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"
	"net/http"

	"github.com/hylzz/long-gateway/config"
	adminapp "github.com/hylzz/long-gateway/internal/application/admin"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
	"github.com/hylzz/long-gateway/internal/interfaces/http/handler"
	"github.com/hylzz/long-gateway/internal/interfaces/http/httperr"
	"github.com/hylzz/long-gateway/internal/interfaces/http/middleware"
)

// RouterParams 声明路由依赖；CORSConfig 返回只读快照，省略时使用启动配置。
type RouterParams struct {
	fx.In

	Config     *config.Server     // 只读启动配置，运行期间不原地修改。
	Logger     *zap.Logger        // 请求日志与异常日志的输出器。
	CORSConfig func() config.CORS `optional:"true"` // 返回当前只读 CORS 快照；允许省略。
	Admin      *adminapp.Service  `optional:"true"` // 依赖关闭时为空，认证接口仍拒绝放行。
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
		adminhttp.Register(admin, p.Admin)
	}

	// 顶层健康检查供探针调用，不受控制面 CORS 策略限制。
	r.GET("/health", handler.Health)

	return r
}
