package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
)

const shutdownTimeout = 10 * time.Second

// Params 声明 HTTP 服务的依赖。
type Params struct {
	fx.In

	Config     *config.Server // 只读启动配置；监听地址和超时变更需要重启。
	Logger     *zap.Logger    // 服务生命周期与异常日志的输出器。
	Router     *gin.Engine    // 已完成路由注册的请求处理器。
	Shutdowner fx.Shutdowner  // Serve 异常退出时通知 Fx 关闭应用。
}

// New 创建 HTTP 服务；监听失败会阻止启动，停止时等待服务协程退出。
func New(lc fx.Lifecycle, p Params) *http.Server {
	srv := &http.Server{
		Addr:           p.Config.System.Addr,
		Handler:        p.Router,
		ReadTimeout:    duration(p.Config.System.ReadTimeout),
		WriteTimeout:   duration(p.Config.System.WriteTimeout),
		MaxHeaderBytes: 1 << 20,
	}
	var done chan struct{}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
			if err != nil {
				return fmt.Errorf("listen http: %w", err)
			}
			srv.Addr = listener.Addr().String()
			done = make(chan struct{})
			go func() {
				defer close(done)
				p.Logger.Info("http server starting", zap.String("addr", srv.Addr))
				if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					p.Logger.Error("http server failed", zap.Error(err))
					if err := p.Shutdowner.Shutdown(fx.ExitCode(1)); err != nil {
						p.Logger.Error("request application shutdown failed", zap.Error(err))
					}
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			shutdownCtx, cancel := context.WithTimeout(ctx, shutdownTimeout)
			defer cancel()
			p.Logger.Info("http server shutting down")
			err := srv.Shutdown(shutdownCtx)
			if err != nil {
				// 优雅关闭超时后主动断开连接，避免退出后遗留服务协程。
				if closeErr := srv.Close(); closeErr != nil {
					err = errors.Join(err, closeErr)
				}
			}
			<-done
			return err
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
