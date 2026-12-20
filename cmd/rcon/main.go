package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/goover-dev/rcon-cli/internal/executor"
)

// Version displays service version in semantic versioning (http://semver.org/).
// Can be replaced while compiling with flag `-ldflags "-X main.Version=${VERSION}"`.
var Version = "develop"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	exec := executor.NewExecutor(os.Stdin, os.Stdout, Version)
	exec.SetErrorWriter(os.Stderr)

	// Close any active network connection immediately when a termination signal arrives.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = exec.Close()
		case <-done:
		}
	}()

	err := exec.RunContext(ctx, os.Args)
	close(done)
	_ = exec.Close()

	if err != nil {
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
