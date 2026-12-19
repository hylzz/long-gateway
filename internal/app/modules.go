// Package app wires the fx modules of each layer into the application graph.
package app

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
	"github.com/hylzz/long-gateway/internal/infrastructure/cache/redis"
	configloader "github.com/hylzz/long-gateway/internal/infrastructure/config"
	"github.com/hylzz/long-gateway/internal/infrastructure/logger"
	pginfra "github.com/hylzz/long-gateway/internal/infrastructure/persistence/postgres"
	"github.com/hylzz/long-gateway/internal/infrastructure/server"
	"github.com/hylzz/long-gateway/internal/interfaces/http"
)

// ConfigModule provides the loaded config.
var ConfigModule = fx.Module("config",
	fx.Provide(LoadConfig),
)

// LoadConfig reads config from path (empty uses default resolution).
func LoadConfig() (*config.Server, error) {
	_, cfg, err := configloader.Load("")
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoggerModule provides the zap logger.
var LoggerModule = fx.Module("logger",
	fx.Provide(func(cfg *config.Server) (*zap.Logger, error) {
		return logger.New(cfg)
	}),
)

// PostgresModule provides the postgres connection pool.
var PostgresModule = fx.Module("postgres",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Server, log *zap.Logger) (*pgxpool.Pool, error) {
		pool, err := pginfra.New(context.Background(), cfg)
		if err != nil {
			return nil, err
		}
		lc.Append(fx.Hook{
			OnStop: func(ctx context.Context) error {
				log.Info("closing postgres connection")
				pginfra.Close(pool)
				return nil
			},
		})
		return pool, nil
	}),
)

// RedisModule provides the redis client.
var RedisModule = fx.Module("redis",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Server, log *zap.Logger) (goredis.Cmdable, error) {
		c, err := redis.New(context.Background(), cfg)
		if err != nil {
			return nil, err
		}
		lc.Append(fx.Hook{
			OnStop: func(ctx context.Context) error {
				log.Info("closing redis connection")
				return redis.Close(c)
			},
		})
		return c, nil
	}),
)

// HTTPModule provides the router and HTTP server.
var HTTPModule = fx.Module("http",
	fx.Provide(http.NewRouter),
	fx.Provide(server.New),
)

// Modules is the ordered set of fx modules composing the application.
var Modules = fx.Options(
	ConfigModule,
	LoggerModule,
	PostgresModule,
	RedisModule,
	HTTPModule,
)
