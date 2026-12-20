package config

// JWT 保存启动时读取的凭证配置；密钥必须通过安全环境变量注入。
type JWT struct {
	SigningKey  string `mapstructure:"signing-key" json:"signing-key" yaml:"signing-key"`
	ExpiresTime string `mapstructure:"expires-time" json:"expires-time" yaml:"expires-time"`
	BufferTime  string `mapstructure:"buffer-time" json:"buffer-time" yaml:"buffer-time"` // 自动续签窗口，必须小于单 token 有效期。
	Issuer      string `mapstructure:"issuer" json:"issuer" yaml:"issuer"`
	SessionTime string `mapstructure:"session-time" json:"session-time" yaml:"session-time"` // 会话绝对有效期，不随 token 续签延长。
}
