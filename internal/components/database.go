package components

import (
	"database/sql"
	"log"
	"time"
	"zolo-platform-go/internal/config"

	"github.com/lib/pq"
	_ "github.com/lib/pq"
)

func LoadDatabase(cfg *config.Config) *sql.DB {

	pgConf := pq.Config{
		Host:     cfg.Database.Host,
		Port:     cfg.Database.Port,
		User:     cfg.Database.User,
		Password: cfg.Database.Pass,
		Database: cfg.Database.Name,
		SSLMode:  pq.SSLModeDisable,
	}

	c, err := pq.NewConnectorConfig(pgConf)
	if err != nil {
		log.Fatal(err)
	}

	instance := sql.OpenDB(c)

	// just make sure the database is connected at first run
	if err := instance.Ping(); err != nil {
		log.Fatal(err)
	}

	instance.SetMaxOpenConns(100)
	instance.SetMaxIdleConns(10)
	instance.SetConnMaxLifetime(5 * time.Minute)
	instance.SetConnMaxIdleTime(1 * time.Minute)

	return instance
}
