package config

import (
	"log"
	"os"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	Application application `mapstructure:"application"`
	Database    database    `mapstructure:"database"`
	ERP         erp         `mapstructure:"erp"`
}

var appConfig = &Config{}

func loadConfigFromFile() *Config {

	configFile := "config.yaml"

	env := os.Getenv("APP_ENV")
	if env == "local" {
		configFile = "config.yaml.local"
	}

	// Read file manually
	content, err := os.ReadFile(configFile)
	if err != nil {
		log.Fatalf("failed to read config file: %v", err)
	}

	// Expand environment variables in the file
	expanded := os.ExpandEnv(string(content))

	// Load into viper
	viper.SetConfigType("yaml")
	err = viper.ReadConfig(strings.NewReader(expanded))
	if err != nil {
		log.Fatalf("error while reading config file, %v", err)
	}

	var cfg = Config{}
	err = viper.Unmarshal(&cfg)
	if err != nil {
		log.Fatalf("error parsing config file to golang struct, %v", err)
	}

	return &cfg
}

func Init() {
	appConfig = loadConfigFromFile()
}

func Get() *Config {
	return appConfig
}
