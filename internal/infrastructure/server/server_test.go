package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
)

func TestShutdownHandlesInflightRequests(t *testing.T) {
	for _, forced := range []bool{false, true} {
		name := "graceful"
		if forced {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			gin.SetMode(gin.ReleaseMode)
			entered := make(chan struct{})
			released := make(chan struct{})
			exited := make(chan struct{})
			router := gin.New()
			router.GET("/slow", func(c *gin.Context) {
				close(entered)
				defer close(exited)
				select {
				case <-released:
					c.String(http.StatusOK, "done")
				case <-c.Request.Context().Done():
				}
			})
			cfg := &config.Server{System: config.System{Addr: "127.0.0.1:0"}}
			var srv *http.Server
			a := fx.New(fx.Supply(cfg, router, zap.NewNop()), fx.Provide(New), fx.Populate(&srv), fx.NopLogger)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := a.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				// 断言失败时也释放被阻塞的 handler 和监听器。
				select {
				case <-released:
				default:
					close(released)
				}
				stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = a.Stop(stopCtx)
			})
			requestDone := make(chan error, 1)
			go func() {
				client := &http.Client{Timeout: time.Second}
				resp, err := client.Get("http://" + srv.Addr + "/slow")
				if err == nil {
					_, err = io.Copy(io.Discard, resp.Body)
					_ = resp.Body.Close()
				}
				requestDone <- err
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("request did not reach handler")
			}
			stopCtx := ctx
			if forced {
				var stopCancel context.CancelFunc
				stopCtx, stopCancel = context.WithTimeout(ctx, 30*time.Millisecond)
				defer stopCancel()
			}
			stopDone := make(chan error, 1)
			go func() { stopDone <- a.Stop(stopCtx) }()
			if forced {
				select {
				case err := <-stopDone:
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("stop error = %v", err)
					}
				case <-ctx.Done():
					t.Fatal("stop ignored deadline")
				}
			} else {
				select {
				case err := <-stopDone:
					t.Fatalf("stop returned before request completed: %v", err)
				case <-time.After(20 * time.Millisecond):
				}
				close(released)
				select {
				case err := <-stopDone:
					if err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatal("graceful stop did not finish")
				}
			}
			select {
			case err := <-requestDone:
				if !forced && err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("HTTP request did not exit")
			}
			select {
			case <-exited:
			case <-ctx.Done():
				t.Fatal("handler did not exit")
			}
		})
	}
}
