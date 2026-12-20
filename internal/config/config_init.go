package config

import (
	"log"
	"os"
	"strconv"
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

	// Apply environment variable fallbacks if empty
	if cfg.Database.Host == "" {
		cfg.Database.Host = getEnvOrDefault("DB_HOST", "127.0.0.1")
	}
	if cfg.Database.Port == 0 {
		if p, err := strconv.ParseUint(os.Getenv("DB_PORT"), 10, 16); err == nil && p > 0 {
			cfg.Database.Port = uint16(p)
		} else {
			cfg.Database.Port = 54321
		}
	}
	if cfg.Database.User == "" {
		cfg.Database.User = getEnvOrDefault("DB_USER", "postgres")
	}
	if cfg.Database.Pass == "" {
		cfg.Database.Pass = getEnvOrDefault("DB_PASS", "SuperAdmin")
	}
	if cfg.Database.Name == "" {
		cfg.Database.Name = getEnvOrDefault("DB_NAME", "zolomart")
	}

	return &cfg
}

func getEnvOrDefault(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func Init() {
	appConfig = loadConfigFromFile()
}

func Get() *Config {
	return appConfig
}
