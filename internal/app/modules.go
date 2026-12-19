// Package app wires the fx modules of each layer into the application graph.
package app

import (
	"context"

	goredis "github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.uber.org/fx"
	"go.uber.org/zap"

	"github.com/hylzz/long-gateway/config"
	configloader "github.com/hylzz/long-gateway/internal/infrastructure/config"
	"github.com/hylzz/long-gateway/internal/infrastructure/cache/redis"
	"github.com/hylzz/long-gateway/internal/infrastructure/logger"
	mongoinfra "github.com/hylzz/long-gateway/internal/infrastructure/persistence/mongo"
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

// MongoModule provides the mongo client.
var MongoModule = fx.Module("mongo",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Server, log *zap.Logger) (*mongo.Client, error) {
		client, err := mongoinfra.New(context.Background(), cfg)
		if err != nil {
			return nil, err
		}
		lc.Append(fx.Hook{
			OnStop: func(ctx context.Context) error {
				log.Info("closing mongo connection")
				return mongoinfra.Disconnect(ctx, client)
			},
		})
		return client, nil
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
	MongoModule,
	RedisModule,
	HTTPModule,
)
