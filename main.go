package main

import (
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"zolo-platform-go/cmd/webserver"
	"zolo-platform-go/cmd/worker"
	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/config"
)

const (
	apiMode    = "api"
	workerMode = "worker"
)

var (
	runmode  string
	loglevel string
)

func init() {
	flag.StringVar(&runmode, "mode", apiMode, "app runmode")
	flag.StringVar(&loglevel, "loglevel", "info", "log level: debug|info|warn|error")
	flag.Parse()

}

func main() {

	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, os.Interrupt, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)

	config.Init()
	components.InitLogger(loglevel)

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
