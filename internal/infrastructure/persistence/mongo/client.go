package mongo

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"github.com/hylzz/long-gateway/config"
)

// New connects to MongoDB and returns a client ready for use. The caller is
// responsible for closing it (see Disconnect) on shutdown.
func New(ctx context.Context, cfg *config.Server) (*mongo.Client, error) {
	if !cfg.System.UseMongo {
		return nil, nil
	}
	opts := options.Client().ApplyURI(cfg.Mongo.URI())
	if cfg.Mongo.MinPoolSize > 0 {
		opts.SetMinPoolSize(cfg.Mongo.MinPoolSize)
	}
	if cfg.Mongo.MaxPoolSize > 0 {
		opts.SetMaxPoolSize(cfg.Mongo.MaxPoolSize)
	}
	if cfg.Mongo.ConnectTimeoutMs > 0 {
		opts.SetConnectTimeout(time.Duration(cfg.Mongo.ConnectTimeoutMs) * time.Millisecond)
	}
	if cfg.Mongo.SocketTimeoutMs > 0 {
		opts.SetSocketTimeout(time.Duration(cfg.Mongo.SocketTimeoutMs) * time.Millisecond)
	}
	if cfg.Mongo.Username != "" {
		opts.SetAuth(options.Credential{
			Username:   cfg.Mongo.Username,
			Password:   cfg.Mongo.Password,
			AuthSource: cfg.Mongo.AuthSource,
		})
	}
	client, err := mongo.Connect(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to connect mongo: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx, nil); err != nil {
		_ = client.Disconnect(ctx)
		return nil, fmt.Errorf("failed to ping mongo: %w", err)
	}
	return client, nil
}

// Database returns the configured database handle, or nil when mongo is disabled.
func Database(client *mongo.Client, cfg *config.Server) *mongo.Database {
	if client == nil {
		return nil
	}
	return client.Database(cfg.Mongo.Database)
}

// Disconnect closes the mongo client. Safe to call on a nil client.
func Disconnect(ctx context.Context, client *mongo.Client) error {
	if client == nil {
		return nil
	}
	return client.Disconnect(ctx)
}
