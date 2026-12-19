package config

// Server is the root config assembled from yaml sections.
type Server struct {
	System   System   `mapstructure:"system" json:"system" yaml:"system"`
	App      App      `mapstructure:"app" json:"app" yaml:"app"`
	JWT      JWT      `mapstructure:"jwt" json:"jwt" yaml:"jwt"`
	Zap      Zap      `mapstructure:"zap" json:"zap" yaml:"zap"`
	Redis    Redis    `mapstructure:"redis" json:"redis" yaml:"redis"`
	Postgres Postgres `mapstructure:"postgres" json:"postgres" yaml:"postgres"`
	Cors     CORS     `mapstructure:"cors" json:"cors" yaml:"cors"`
}
