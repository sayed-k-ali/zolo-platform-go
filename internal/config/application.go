package config

type application struct {
	Environment string `mapstructure:"environment"`
	ServerPort  int    `mapstructure:"server_port"`
	LogLevel    string `mapstructure:"log_level"`
}
