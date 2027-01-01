package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/KlebersonDuarte/sternway/internal/controller"
	"github.com/KlebersonDuarte/sternway/internal/traffic"
)

const usage = `Usage:
  sternway controller --namespaces <names> --prometheus <address>
  sternway traffic --url <address> [--host <name>] [--every 200ms] [--book-every 75]`

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	switch command {
	case "controller":
		runController(ctx, os.Args[2:], log)
	case "traffic":
		runTraffic(ctx, os.Args[2:], log)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}

func runController(ctx context.Context, arguments []string, log *slog.Logger) {
	flags := flag.NewFlagSet("controller", flag.ExitOnError)
	namespaces := flags.String("namespaces", "", "namespaces of the applications, separated by commas")
	prometheus := flags.String("prometheus", "", "address of Prometheus")
	_ = flags.Parse(arguments)

	config := controller.Config{
		Namespaces: strings.FieldsFunc(*namespaces, func(character rune) bool { return character == ',' }),
		Prometheus: *prometheus,
	}
	if err := controller.Run(ctx, config, log); err != nil {
		log.Error("the controller stopped", "reason", err)
		os.Exit(1)
	}
}

func runTraffic(ctx context.Context, arguments []string, log *slog.Logger) {
	flags := flag.NewFlagSet("traffic", flag.ExitOnError)
	config := traffic.Config{Waiting: 20, Timeout: 5 * time.Second, Summary: 30 * time.Second}
	flags.StringVar(&config.URL, "url", "", "address that receives the requests")
	flags.StringVar(&config.Host, "host", "", "name of the application at that address")
	flags.DurationVar(&config.Every, "every", 200*time.Millisecond, "time between two requests")
	flags.IntVar(&config.BookEvery, "book-every", 75, "one booking for this number of requests")
	_ = flags.Parse(arguments)

	visitors, err := traffic.New(config, log)
	if err != nil {
		log.Error("wrong settings", "reason", err)
		os.Exit(2)
	}
	visitors.Run(ctx)
}
