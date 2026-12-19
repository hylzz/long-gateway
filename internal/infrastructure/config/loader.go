package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"

	rootconfig "github.com/hylzz/long-gateway/config"
)

// Load reads the config file and returns the decoded config plus the viper
// instance (so callers can attach additional OnConfigChange hooks).
//
// Path priority: explicit path arg > LGW_CONFIG env > default configs/config.yaml.
func Load(path string) (*viper.Viper, *rootconfig.Server, error) {
	if path == "" {
		path = resolvePath()
	}
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		return nil, nil, fmt.Errorf("failed to read config file %s: %w", path, err)
	}
	cfg := &rootconfig.Server{}
	if err := v.Unmarshal(cfg); err != nil {
		return nil, nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	v.OnConfigChange(func(e fsnotify.Event) {
		var fresh rootconfig.Server
		if err := v.Unmarshal(&fresh); err != nil {
			fmt.Fprintf(os.Stderr, "config reload unmarshal failed: %v\n", err)
			return
		}
	})
	v.WatchConfig()
	return v, cfg, nil
}

func resolvePath() string {
	if env := os.Getenv("LGW_CONFIG"); env != "" {
		return env
	}
	def := filepath.Join("configs", "config.yaml")
	if _, err := os.Stat(def); err != nil {
		return "configs/config.yaml"
	}
	return def
}
