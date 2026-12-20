// Package config 负责配置文件读取、环境变量覆盖和文件变更监听。
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"

	rootconfig "github.com/hylzz/long-gateway/config"
)

// ResolvePath 按显式路径、LGW_CONFIG、默认文件的顺序选择配置文件。
func ResolvePath(path string) string {
	if path != "" {
		return path
	}
	if path := os.Getenv("LGW_CONFIG"); path != "" {
		return path
	}
	return filepath.Join("configs", "config.yaml")
}

// Load 返回独立的配置快照，不启动监听；调用方不得并发修改已发布的快照。
// 环境变量优先于 YAML，例如 LGW_SYSTEM_USE_REDIS 和 LGW_POSTGRES_PASSWORD。
func Load(path string) (*rootconfig.Server, error) {
	v := viper.New()
	v.SetConfigFile(ResolvePath(path))
	v.SetConfigType("yaml")
	v.SetEnvPrefix("LGW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	v.AllowEmptyEnv(true)
	// 显式绑定所有配置字段，使 YAML 中缺失的字段也能从环境变量读取。
	bindEnv(v, reflect.TypeOf(rootconfig.Server{}), "")
	if err := v.ReadInConfig(); err != nil {
		var parseErr viper.ConfigParseError
		if errors.As(err, &parseErr) {
			// 解析异常可能回显配置原文，启动错误同样不能包含凭证。
			return nil, errors.New("parse config: invalid YAML")
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg := &rootconfig.Server{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, errors.New("decode config: invalid value type")
	}
	// 首次密码只允许环境注入，不从持久化配置文件读取。
	cfg.Admin.BootstrapPassword = os.Getenv("LGW_ADMIN_BOOTSTRAP_PASSWORD")
	if _, _, err := net.SplitHostPort(cfg.System.Addr); err != nil {
		return nil, fmt.Errorf("system.addr must contain a host and port")
	}
	if cfg.System.ReadTimeout < 0 || cfg.System.WriteTimeout < 0 {
		return nil, fmt.Errorf("http timeouts must not be negative")
	}
	switch cfg.Cors.Mode {
	case "", rootconfig.CORSModeAllowAll, rootconfig.CORSModeWhitelist, rootconfig.CORSModeStrictWhitelist:
	default:
		return nil, fmt.Errorf("invalid cors mode")
	}
	return cfg, nil
}

func bindEnv(v *viper.Viper, typ reflect.Type, prefix string) {
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		key := prefix + field.Tag.Get("mapstructure")
		if field.Type.Kind() == reflect.Struct {
			bindEnv(v, field.Type, key+".")
			continue
		}
		// key 由静态结构体标签生成，BindEnv 的非空参数约束始终成立。
		_ = v.BindEnv(key)
	}
}

// Watch 监听配置文件并发布成功解析的快照，失败时仅通知 onError。
// 回调串行执行；返回的关闭函数负责停止监听并等待回调退出，只能调用一次。
func Watch(path string, onChange func(*rootconfig.Server), onError func(error)) (func() error, error) {
	path, err := filepath.Abs(ResolvePath(path))
	if err != nil {
		return nil, fmt.Errorf("resolve config path: %w", err)
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create config watcher: %w", err)
	}
	// 监听目录而不是文件，兼容编辑器通过重命名替换文件的保存方式。
	if err := watcher.Add(filepath.Dir(path)); err != nil {
		_ = watcher.Close()
		return nil, fmt.Errorf("watch config directory: %w", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if event.Name != path || event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
					continue
				}
				cfg, err := Load(path)
				if err != nil {
					onError(err)
					continue
				}
				onChange(cfg)
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				onError(err)
			}
		}
	}()
	return func() error { err := watcher.Close(); <-done; return err }, nil
}
