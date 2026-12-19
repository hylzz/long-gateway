package config

type App struct {
	Node  string `mapstructure:"node" json:"node" yaml:"node"`
	AppID string `mapstructure:"app-id" json:"app-id" yaml:"app-id"`
	Env   string `mapstructure:"env" json:"env" yaml:"env"`
}
