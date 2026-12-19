package redis

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"

	"github.com/hylzz/long-gateway/config"
)

// New returns a redis client (single-node or cluster) or nil when redis is disabled.
func New(ctx context.Context, cfg *config.Server) (redis.Cmdable, error) {
	if !cfg.System.UseRedis {
		return nil, nil
	}
	if cfg.Redis.UseCluster {
		c := redis.NewClusterClient(&redis.ClusterOptions{
			Addrs:    cfg.Redis.ClusterAddrs,
			Password: cfg.Redis.Password,
		})
		if err := c.Ping(ctx).Err(); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("failed to ping redis cluster: %w", err)
		}
		return c, nil
	}
	c := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	if err := c.Ping(ctx).Err(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("failed to ping redis: %w", err)
	}
	return c, nil
}

// Close closes the redis client. Safe to call on a nil client.
func Close(c redis.Cmdable) error {
	if c == nil {
		return nil
	}
	if cl, ok := c.(interface{ Close() error }); ok {
		return cl.Close()
	}
	return nil
}
