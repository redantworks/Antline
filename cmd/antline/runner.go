package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/redantworks/antline/internal/config"
	"github.com/redantworks/antline/internal/runner"
)

func runRunner(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("runner", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the returned error is logged once
	role := flags.String("role", "", "agent, verify or install")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errUsage
	}
	cfg, err := config.LoadRunner(*role)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return runner.Serve(ctx, runner.ServerConfig(*cfg))
}
