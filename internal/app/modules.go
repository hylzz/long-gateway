// Package app 通过 Fx 装配各层依赖并管理基础设施生命周期。
package app

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
	adminapp "github.com/hylzz/long-gateway/internal/application/admin"
	"github.com/hylzz/long-gateway/internal/infrastructure/auth"
	"github.com/hylzz/long-gateway/internal/infrastructure/cache/redis"
	configloader "github.com/hylzz/long-gateway/internal/infrastructure/config"
	"github.com/hylzz/long-gateway/internal/infrastructure/logger"
	pginfra "github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
	"github.com/hylzz/long-gateway/internal/infrastructure/server"
	httpiface "github.com/hylzz/long-gateway/internal/interfaces/http"
	adminhttp "github.com/hylzz/long-gateway/internal/interfaces/http/admin"
)

const dependencyPingTimeout = 10 * time.Second

// loadedConfig 分别保存启动配置和热重载后的配置；更新时替换整份配置，不修改已发布的值。
type loadedConfig struct {
	path    string                        // 启动时选定的配置文件路径，后续不重新选择。
	initial *config.Server                // 基础设施使用的启动快照，修改需要重启。
	current atomic.Pointer[config.Server] // 原子发布最新合法快照，目前仅 CORS 消费。
}

// ConfigModule 提供启动配置，以及读取当前 CORS 配置的函数。
var ConfigModule = fx.Module("config",
	fx.Provide(loadConfig),
	fx.Provide(func(c *loadedConfig) *config.Server { return c.initial }),
	fx.Provide(func(c *loadedConfig) func() config.CORS {
		return func() config.CORS { return c.current.Load().Cors }
	}),
)

func loadConfig(path string) (*loadedConfig, error) {
	path = configloader.ResolvePath(path)
	cfg, err := configloader.Load(path)
	if err != nil {
		return nil, err
	}
	loaded := &loadedConfig{path: path, initial: cfg}
	loaded.current.Store(cfg)
	return loaded, nil
}

func registerConfigWatcher(lc fx.Lifecycle, cfg *loadedConfig, log *zap.Logger) {
	var closeWatch func() error
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			var err error
			closeWatch, err = configloader.Watch(cfg.path, func(fresh *config.Server) {
				cfg.current.Store(fresh)
			}, func(error) {
				// 解析错误可能包含配置原文，避免把密码等敏感值写入日志。
				log.Warn("config reload failed; keeping previous CORS configuration")
			})
			return err
		},
		OnStop: func(ctx context.Context) error { return closeWatch() },
	})
}

// LoggerModule 提供结构化日志。
var LoggerModule = fx.Module("logger",
	fx.Provide(func(cfg *config.Server) (*zap.Logger, error) {
		return logger.New(cfg)
	}),
)

// PostgresModule 提供连接池，在启动阶段验证连接，在停止阶段释放资源。
var PostgresModule = fx.Module("postgres",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Server, log *zap.Logger) (*pgxpool.Pool, error) {
		pool, err := pginfra.New(context.Background(), cfg)
		if err != nil {
			return nil, err
		}
		lc.Append(fx.Hook{
			OnStart: func(ctx context.Context) error {
				if pool == nil {
					return nil
				}
				pingCtx, cancel := context.WithTimeout(ctx, dependencyPingTimeout)
				defer cancel()
				if err := pool.Ping(pingCtx); err != nil {
					pool.Close()
					return fmt.Errorf("ping postgres: %w", err)
				}
				return nil
			},
			OnStop: func(ctx context.Context) error {
				log.Info("closing postgres connection")
				pginfra.Close(pool)
				return nil
			},
		})
		return pool, nil
	}),
)

// RedisModule 提供 Redis 客户端，启用时必须在 HTTP 服务启动前完成连接验证。
var RedisModule = fx.Module("redis",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Server, log *zap.Logger) goredis.Cmdable {
		c := redis.New(cfg)
		lc.Append(fx.Hook{
			OnStart: func(ctx context.Context) error {
				if c == nil {
					return nil
				}
				pingCtx, cancel := context.WithTimeout(ctx, dependencyPingTimeout)
				defer cancel()
				if err := c.Ping(pingCtx).Err(); err != nil {
					_ = redis.Close(c)
					return fmt.Errorf("ping redis: %w", err)
				}
				return nil
			},
			OnStop: func(ctx context.Context) error {
				log.Info("closing redis connection")
				return redis.Close(c)
			},
		})
		return c
	}),
)

// HTTPModule 提供路由和 HTTP 服务。
var HTTPModule = fx.Module("http",
	fx.Provide(adminhttp.NewAuthHandler, adminhttp.NewUserHandler, adminhttp.NewRoleHandler, adminhttp.NewMenuHandler, adminhttp.NewAPIHandler),
	fx.Provide(httpiface.NewRouter),
	fx.Provide(server.New),
)

// AdminModule 创建认证、账号、角色和菜单服务；数据库或 Redis 关闭时，业务接口返回不可用，不允许匿名访问。
var AdminModule = fx.Module("admin",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Server, pool *pgxpool.Pool, client goredis.Cmdable) (*adminapp.AuthService, error) {
		if pool == nil || client == nil {
			return nil, nil
		}
		tokens, tokenTTL, sessionTTL, err := auth.NewTokens(cfg.JWT)
		if err != nil {
			return nil, err
		}
		renewBefore := 5 * time.Minute
		if cfg.JWT.BufferTime != "" {
			renewBefore, err = time.ParseDuration(cfg.JWT.BufferTime)
		}
		if err != nil || renewBefore < time.Second || renewBefore >= tokenTTL || renewBefore%time.Second != 0 {
			return nil, fmt.Errorf("jwt.buffer-time must be a positive whole-second duration shorter than expires-time")
		}
		passwords, err := auth.NewPasswords()
		if err != nil {
			return nil, err
		}
		lc.Append(fx.Hook{OnStart: func(ctx context.Context) error {
			if err := pginfra.CheckSchema(ctx, pool); err != nil {
				return err
			}
			return adminapp.BootstrapAdmin(ctx, pginfra.NewAdminRepository(pool), passwords, cfg.Admin.BootstrapUsername, cfg.Admin.BootstrapPassword)
		}})
		return adminapp.NewAuthService(pginfra.NewAdminRepository(pool), redis.NewAdminSessions(client),
			tokens, passwords, tokenTTL, sessionTTL, renewBefore), nil
	}, func(pool *pgxpool.Pool, client goredis.Cmdable) *adminapp.AuthorizationExecutor {
		if pool == nil || client == nil {
			return nil
		}
		return adminapp.NewAuthorizationExecutor(pginfra.NewAuthorizationRepository(pool), auth.NewPolicy)
	}),
	fx.Provide(func(executor *adminapp.AuthorizationExecutor) (*adminapp.UserService, error) {
		if executor == nil {
			return adminapp.NewUserService(nil, nil), nil
		}
		passwords, err := auth.NewPasswords()
		if err != nil {
			return nil, err
		}
		return adminapp.NewUserService(executor, passwords), nil
	}),
	fx.Provide(adminapp.NewRoleService, adminapp.NewMenuService, adminapp.NewPermissionCatalog),
)

// Modules 组合基础设施模块；调用方需通过 fx.Supply 提供配置文件路径字符串。
var Modules = fx.Options(
	ConfigModule,
	LoggerModule,
	PostgresModule,
	RedisModule,
	AdminModule,
	HTTPModule,
	// 通过 fx.Invoke 请求这些依赖，确保 Fx 创建连接并注册启动检查。
	// 按数据库、Redis、HTTP 的依赖顺序注册钩子，启动时最后监听 HTTP，停止时最先关闭 HTTP。
	fx.Invoke(func(*pgxpool.Pool, goredis.Cmdable, *http.Server) {}),
	// 配置文件监听最后启动；若监听创建失败，Fx 会停止已启动的 HTTP、Redis 和数据库。
	fx.Invoke(registerConfigWatcher),
)
