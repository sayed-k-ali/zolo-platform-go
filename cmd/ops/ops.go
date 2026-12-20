package ops

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"zolo-platform-go/internal/components"
	"zolo-platform-go/internal/config"
	"zolo-platform-go/internal/db"
	opsService "zolo-platform-go/internal/ops"
)

func Start() func() {
	args := os.Args[1:] // Strip binary and -mode=ops

	if len(args) == 0 {
		printUsage()
		os.Exit(1)
	}

	cmd := args[0]

	dbConn := components.LoadDatabase(config.Get())
	repo := db.NewRepository(dbConn)
	service := opsService.NewService(repo)
	ctx := context.Background()

	switch cmd {
	case "queue-stats":
		res, err := service.GetQueueStats(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)

	case "inspect":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: ./zolo-platform-go inspect <order_id>")
			os.Exit(1)
		}
		orderID := args[1]
		res, err := service.InspectOrder(ctx, orderID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)

	case "replay":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: ./zolo-platform-go replay <order_id> [--confirm]")
			os.Exit(1)
		}

		replayFlags := flag.NewFlagSet("replay", flag.ExitOnError)
		confirm := replayFlags.Bool("confirm", false, "Execute replay (defaults to dry-run)")
		confirmShort := replayFlags.Bool("y", false, "Execute replay (shortcut for --confirm)")
		_ = replayFlags.Parse(args[2:])

		orderID := args[1]
		isConfirmed := *confirm || *confirmShort

		res, err := service.ReplayOrder(ctx, orderID, isConfirmed)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		printJSON(res)

	default:
		fmt.Fprintf(os.Stderr, "Unknown ops command: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}

	return func() {}
}

func printUsage() {
	fmt.Print(`ZOLO Ops CLI Tooling
Usage:
  ./zolo-platform-go <command> [arguments]

Commands:
  queue-stats                  Display overall queue metrics and job counts
  inspect <order_id>           Inspect state, attempts, last error, and trace ID for an order
  replay <order_id> [--confirm] Replay a dead-lettered order (defaults to dry-run)
`)
}

func printJSON(v interface{}) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
