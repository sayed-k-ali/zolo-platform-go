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

	return &cfg
}

func Init() {
	appConfig = loadConfigFromFile()
}

func InitMockConfig() {
	port := uint16(54321)
	if p, err := strconv.ParseUint(os.Getenv("DB_PORT"), 10, 16); err == nil && p > 0 {
		port = uint16(p)
	}

	serverPort := 8081
	if sp, err := strconv.Atoi(os.Getenv("SERVER_PORT")); err == nil && sp > 0 {
		serverPort = sp
	}

	appConfig = &Config{
		Application: application{
			Environment: getEnvOrDefault("APP_ENV", "test"),
			LogLevel:    getEnvOrDefault("LOG_LEVEL", "info"),
			ServerPort:  serverPort,
		},
		Database: database{
			Host: getEnvOrDefault("DB_HOST", "127.0.0.1"),
			Port: port,
			User: getEnvOrDefault("DB_USER", "postgres"),
			Pass: getEnvOrDefault("DB_PASS", "SuperAdmin"),
			Name: getEnvOrDefault("DB_NAME", "zolomart"),
		},
		ERP: erp{
			BaseURL: getEnvOrDefault("ERP_BASE_URL", "http://127.0.0.1:8080"),
		},
	}
}

func getEnvOrDefault(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func Get() *Config {
	return appConfig
}
