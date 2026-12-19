package logger

import (
	"fmt"
	"os"
	"path/filepath"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/hylzz/long-gateway/config"
)

// New builds a zap.Logger from cfg with node/app_id/env static fields.
func New(cfg *config.Server) (*zap.Logger, error) {
	if cfg.Zap.Director != "" {
		if err := os.MkdirAll(cfg.Zap.Director, 0o755); err != nil {
			return nil, fmt.Errorf("failed to create log directory: %w", err)
		}
	}
	levels := cfg.Zap.Levels()
	cores := make([]zapcore.Core, 0, len(levels))
	for _, lv := range levels {
		cores = append(cores, newCore(cfg, lv))
	}
	opts := []zap.Option{zap.AddStacktrace(zapcore.ErrorLevel)}
	if cfg.Zap.ShowLine {
		opts = append(opts, zap.AddCaller())
	}
	logger := zap.New(zapcore.NewTee(cores...), opts...).
		With(
			zap.String("node", cfg.App.Node),
			zap.String("app_id", cfg.App.AppID),
			zap.String("env", cfg.App.Env),
		)
	zap.ReplaceGlobals(logger)
	return logger, nil
}

func newCore(cfg *config.Server, lv zapcore.Level) zapcore.Core {
	enc := cfg.Zap.Encoder()
	consoleWS, fileWS := sinks(cfg, lv)
	if cfg.Zap.LogInConsole && consoleWS != nil && fileWS != nil {
		return zapcore.NewCore(enc, zapcore.NewMultiWriteSyncer(consoleWS, fileWS), lv)
	}
	if fileWS != nil {
		return zapcore.NewCore(enc, fileWS, lv)
	}
	if consoleWS != nil {
		return zapcore.NewCore(enc, consoleWS, lv)
	}
	// No console/file sink configured: default to stdout so logs are never lost.
	return zapcore.NewCore(enc, zapcore.Lock(os.Stdout), lv)
}

func sinks(cfg *config.Server, lv zapcore.Level) (console, file zapcore.WriteSyncer) {
	if cfg.Zap.LogInConsole {
		console = zapcore.Lock(os.Stdout)
	}
	if cfg.Zap.Director != "" {
		name := filepath.Join(cfg.Zap.Director, lv.String()+".log")
		f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			file = zapcore.AddSync(f)
		}
	}
	return console, file
}
