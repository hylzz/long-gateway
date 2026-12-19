package config

import (
	"fmt"
	"net/url"
)

type Postgres struct {
	Host             string `mapstructure:"host" json:"host" yaml:"host"`
	Port             string `mapstructure:"port" json:"port" yaml:"port"`
	Database         string `mapstructure:"database" json:"database" yaml:"database"`
	Username         string `mapstructure:"username" json:"username" yaml:"username"`
	Password         string `mapstructure:"password" json:"password" yaml:"password"`
	SSLMode          string `mapstructure:"ssl-mode" json:"ssl-mode" yaml:"ssl-mode"`
	MaxConns         int32  `mapstructure:"max-conns" json:"max-conns" yaml:"max-conns"`
	MinConns         int32  `mapstructure:"min-conns" json:"min-conns" yaml:"min-conns"`
	ConnectTimeoutMs int    `mapstructure:"connect-timeout-ms" json:"connect-timeout-ms" yaml:"connect-timeout-ms"`
}

func (p *Postgres) DSN() string {
	host := p.Host
	if host == "" {
		host = "127.0.0.1"
	}
	port := p.Port
	if port == "" {
		port = "5432"
	}
	ssl := p.SSLMode
	if ssl == "" {
		ssl = "disable"
	}
	u := &url.URL{
		Scheme: "postgres",
		Host:   host + ":" + port,
		Path:   "/" + p.Database,
	}
	if p.Username != "" {
		if p.Password != "" {
			u.User = url.UserPassword(p.Username, p.Password)
		} else {
			u.User = url.User(p.Username)
		}
	}
	q := url.Values{}
	q.Set("sslmode", ssl)
	if p.ConnectTimeoutMs > 0 {
		q.Set("connect_timeout", fmt.Sprintf("%d", (p.ConnectTimeoutMs+999)/1000))
	}
	u.RawQuery = q.Encode()
	return u.String()
}
