package webserver

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"time"
	"zolo-platform-go/internal/api"
	"zolo-platform-go/internal/config"
)

var (
	srv *http.Server
)

func Start() (stopFunc func()) {

	portNumber := fmt.Sprintf(":%d", config.Get().Application.ServerPort)

	srv = &http.Server{
		Addr:    portNumber,
		Handler: api.NewRouter(),
	}

	slog.Info("Starting the http service", "port", portNumber)
	go func() {
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("error starting up the server", err)
		}

	}()

	return func() {
		GracefulShutdown()
	}

}

func GracefulShutdown() {

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	slog.InfoContext(ctx, "shutting down the webserver...")
	err := srv.Shutdown(ctx)
	if err != nil {
		log.Fatal("Error while shutdown the server", err)
	}

	slog.InfoContext(ctx, "webserver is shutdown gracefully.")

}
