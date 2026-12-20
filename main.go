package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
	mcpCmd "zolo-platform-go/cmd/mcp"
	opsCmd "zolo-platform-go/cmd/ops"
	"zolo-platform-go/cmd/webserver"
	"zolo-platform-go/cmd/worker"
	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/components/logger"
	"zolo-platform-go/internal/config"
)

const (
	apiMode    = "api"
	workerMode = "worker"
	opsMode    = "ops"
	mcpMode    = "mcp"
)

var (
	runmode string
)

func init() {
	flag.StringVar(&runmode, "mode", opsMode, "app runmode (api|worker|mcp). if no argument passed, the default mode is CLI ops mode")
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
	var mcpDone <-chan struct{}

	switch runmode {
	case apiMode:
		stopFunc = webserver.Start()
	case workerMode:
		stopFunc = worker.Start()
	case opsMode:
		opsCmd.Start()
		os.Exit(0)
	case mcpMode:
		stopFunc, mcpDone = mcpCmd.Start()
	default:
		opsCmd.Start()
		os.Exit(0)
	}

	select {
	case <-stopChan:
	case <-mcpDone:
	}

	if stopFunc != nil {
		stopFunc()
	}
	os.Exit(0)

}
