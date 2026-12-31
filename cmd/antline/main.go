// Command antline runs the API, the worker, or a runner.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var errUsage = errors.New("usage: antline api | worker | runner --role=agent|verify|install")

func main() {
	time.Local = time.UTC // all timestamps are UTC
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "api" && len(rest) == 0:
		return runAPI(ctx)
	case cmd == "worker" && len(rest) == 0:
		return runWorker(ctx)
	case cmd == "runner":
		return runRunner(ctx, rest)
	}
	return errUsage
}
