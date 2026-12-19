package http

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
	"github.com/hylzz/long-gateway/internal/interfaces/http/handler"
	"github.com/hylzz/long-gateway/internal/interfaces/http/middleware"
)

// RouterParams bundles router dependencies injected by fx.
type RouterParams struct {
	fx.In

	Config *config.Server
	Logger *zap.Logger
}

// NewRouter builds the gin engine with global middleware and the data/control
// plane route groups mounted.
func NewRouter(p RouterParams) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(middleware.RequestMeta())
	r.Use(middleware.Recovery(p.Logger))
	r.Use(middleware.AccessLog(p.Logger))

	// Data plane: /v1/*
	v1 := r.Group("/v1")
	{
		v1.GET("/health", handler.Health)
	}

	// Control plane: /admin/v1/*
	admin := r.Group("/admin/v1")
	admin.Use(middleware.CORS(&p.Config.Cors))
	{
		admin.GET("/ping", handler.Ping)
	}

	// Top-level /health mirror for K8s liveness without /v1 prefix.
	r.GET("/health", handler.Health)

	return r
}
