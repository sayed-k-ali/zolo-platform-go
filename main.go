package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	"zolo-platform-go/cmd/webserver"
	"zolo-platform-go/cmd/worker"
	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/components/logger"
	"zolo-platform-go/internal/config"
)

const (
	apiMode    = "api"
	workerMode = "worker"
)

var (
	runmode string
)

func init() {
	flag.StringVar(&runmode, "mode", apiMode, "app runmode")
	flag.Parse()

}

func main() {

	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, os.Interrupt, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)

	config.Init()
	logger.InitLogger(config.Get().Application.LogLevel)
	components.InitMetrics()

	mainCtx := context.Background()

	shutdownTracer, err := components.InitTracer(mainCtx, "zolo-"+runmode)
	if err != nil {
		log.Fatalf("failed to init tracer: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(mainCtx, 5*time.Second)
		defer cancel()
		_ = shutdownTracer(ctx)
	}()

	var stopFunc func()

	switch runmode {
	case apiMode:
		stopFunc = webserver.Start()
	case workerMode:
		stopFunc = worker.Start()
	default:
		slog.Error("runmode is not valid, the valid options is -mode=<api|worker>. api will be choose as a default mode")
	}

	for {
		<-stopChan

		stopFunc()
		os.Exit(0)
	}

}
