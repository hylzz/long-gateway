package config

const (
	// CORSModeAllowAll 反射任意 Origin，仅适合开发环境。
	CORSModeAllowAll = "allow-all"
	// CORSModeWhitelist 仅为匹配的 Origin 输出跨域许可。
	CORSModeWhitelist = "whitelist"
	// CORSModeStrictWhitelist 拒绝不在白名单内的请求。
	CORSModeStrictWhitelist = "strict-whitelist"
)

// CORS 定义控制面跨域策略；运行时发布后只能读取，不能原地修改白名单。
type CORS struct {
	Mode      string          `mapstructure:"mode" json:"mode" yaml:"mode"`                // 模式为空时使用 allow-all。
	Whitelist []CORSWhitelist `mapstructure:"whitelist" json:"whitelist" yaml:"whitelist"` // Origin 精确匹配，顺序决定重复项的优先级。
}

// CORSWhitelist 定义一个 Origin 的跨域许可，不支持通配或正则匹配。
type CORSWhitelist struct {
	AllowOrigin      string `mapstructure:"allow-origin" json:"allow-origin" yaml:"allow-origin"`                // 允许的完整 Origin，包含协议及必要端口。
	AllowMethods     string `mapstructure:"allow-methods" json:"allow-methods" yaml:"allow-methods"`             // 逗号分隔的允许方法列表。
	AllowHeaders     string `mapstructure:"allow-headers" json:"allow-headers" yaml:"allow-headers"`             // 逗号分隔的允许请求头列表。
	ExposeHeaders    string `mapstructure:"expose-headers" json:"expose-headers" yaml:"expose-headers"`          // 浏览器脚本可读取的响应头列表。
	AllowCredentials bool   `mapstructure:"allow-credentials" json:"allow-credentials" yaml:"allow-credentials"` // 是否允许浏览器携带凭证。
}
