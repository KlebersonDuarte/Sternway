package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/KlebersonDuarte/sternway/internal/traffic"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "traffic" {
		fmt.Fprintln(os.Stderr, "Usage: sternway traffic --url <address> [--host <name>] [--every 200ms] [--book-every 75]")
		os.Exit(2)
	}

	flags := flag.NewFlagSet("traffic", flag.ExitOnError)
	config := traffic.Config{Waiting: 20, Timeout: 5 * time.Second, Summary: 30 * time.Second}
	flags.StringVar(&config.URL, "url", "", "address that receives the requests")
	flags.StringVar(&config.Host, "host", "", "name of the application at that address")
	flags.DurationVar(&config.Every, "every", 200*time.Millisecond, "time between two requests")
	flags.IntVar(&config.BookEvery, "book-every", 75, "one booking for this number of requests")
	_ = flags.Parse(os.Args[2:])

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	visitors, err := traffic.New(config, log)
	if err != nil {
		log.Error("wrong settings", "reason", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	visitors.Run(ctx)
}
