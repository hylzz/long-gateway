package config

import (
	"fmt"
	"strings"
)

type Mongo struct {
	Database         string      `json:"database" yaml:"database" mapstructure:"database"`
	Username         string      `json:"username" yaml:"username" mapstructure:"username"`
	Password         string      `json:"password" yaml:"password" mapstructure:"password"`
	AuthSource       string      `json:"auth-source" yaml:"auth-source" mapstructure:"auth-source"`
	MinPoolSize      uint64      `json:"min-pool-size" yaml:"min-pool-size" mapstructure:"min-pool-size"`
	MaxPoolSize      uint64      `json:"max-pool-size" yaml:"max-pool-size" mapstructure:"max-pool-size"`
	SocketTimeoutMs  int64       `json:"socket-timeout-ms" yaml:"socket-timeout-ms" mapstructure:"socket-timeout-ms"`
	ConnectTimeoutMs int64       `json:"connect-timeout-ms" yaml:"connect-timeout-ms" mapstructure:"connect-timeout-ms"`
	Hosts            []*MongoHost `json:"hosts" yaml:"hosts" mapstructure:"hosts"`
}

type MongoHost struct {
	Host string `json:"host" yaml:"host" mapstructure:"host"`
	Port string `json:"port" yaml:"port" mapstructure:"port"`
}

func (x *Mongo) URI() string {
	hosts := make([]string, 0, len(x.Hosts))
	for _, h := range x.Hosts {
		if h.Host != "" && h.Port != "" {
			hosts = append(hosts, h.Host+":"+h.Port)
		}
	}
	if len(hosts) == 0 {
		hosts = append(hosts, "127.0.0.1:27017")
	}
	if x.AuthSource != "" {
		return fmt.Sprintf("mongodb://%s/%s?authSource=%s", strings.Join(hosts, ","), x.Database, x.AuthSource)
	}
	return fmt.Sprintf("mongodb://%s/%s", strings.Join(hosts, ","), x.Database)
}
