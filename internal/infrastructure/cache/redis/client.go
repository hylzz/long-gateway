package redis

import (
	"github.com/redis/go-redis/v9"

	"github.com/hylzz/long-gateway/config"
)

// New 创建单机或集群客户端但不验证连接；调用方负责 Ping 和 Close。
// Redis 关闭时返回 nil。
func New(cfg *config.Server) redis.Cmdable {
	if !cfg.System.UseRedis {
		return nil
	}
	if cfg.Redis.UseCluster {
		c := redis.NewClusterClient(&redis.ClusterOptions{
			Addrs:                 cfg.Redis.ClusterAddrs,
			Password:              cfg.Redis.Password,
			ContextTimeoutEnabled: true,
		})
		return c
	}
	c := redis.NewClient(&redis.Options{
		Addr:                  cfg.Redis.Addr,
		Password:              cfg.Redis.Password,
		DB:                    cfg.Redis.DB,
		ContextTimeoutEnabled: true,
	})
	return c
}

// Close 关闭 Redis 客户端，允许传入 nil。
func Close(c redis.Cmdable) error {
	if c == nil {
		return nil
	}
	if cl, ok := c.(interface{ Close() error }); ok {
		return cl.Close()
	}
	return nil
}
