package webserver

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"time"
	"zolo-platform-go/internal/api"
)

var (
	srv *http.Server
)

func Start() (stopFunc func()) {

	srv = &http.Server{
		Addr:    ":8081",
		Handler: api.NewRouter(),
	}

	slog.Info("Server run on port :8081")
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
