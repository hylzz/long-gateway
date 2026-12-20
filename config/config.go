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
	Admin    Admin    `mapstructure:"admin" json:"admin" yaml:"admin"`
}

// Admin 保存首次平台管理员初始化参数，已有账号不会被这些参数覆盖。
type Admin struct {
	BootstrapUsername string `mapstructure:"bootstrap-username" json:"bootstrap-username" yaml:"bootstrap-username"` // 部署后保持稳定的种子账号名。
	BootstrapPassword string `mapstructure:"bootstrap-password" json:"-" yaml:"-"`                                   // 仅从 LGW_ADMIN_BOOTSTRAP_PASSWORD 安全注入。
}
