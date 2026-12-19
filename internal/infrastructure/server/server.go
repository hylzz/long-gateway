package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
)

// Params bundles the HTTP server dependencies injected by fx.
type Params struct {
	fx.In

	Config *config.Server
	Logger *zap.Logger
	Router *gin.Engine
}

// New creates the HTTP server and registers its lifecycle hooks with fx.
func New(lc fx.Lifecycle, p Params) *http.Server {
	srv := &http.Server{
		Addr:           p.Config.System.Addr,
		Handler:        p.Router,
		ReadTimeout:    duration(p.Config.System.ReadTimeout),
		WriteTimeout:   duration(p.Config.System.WriteTimeout),
		MaxHeaderBytes: 1 << 20,
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			go func() {
				p.Logger.Info("http server starting", zap.String("addr", srv.Addr))
				if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					p.Logger.Fatal("http server failed", zap.Error(err))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			p.Logger.Info("http server shutting down")
			return srv.Shutdown(shutdownCtx)
		},
	})
	return srv
}

func duration(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}
