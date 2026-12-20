package main

import (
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
	exec := executor.NewExecutor(os.Stdin, os.Stdout, Version)
	exec.SetErrorWriter(os.Stderr)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		_ = exec.Close()
		os.Exit(130)
	}()

	err := exec.Run(os.Args)
	signal.Stop(sigCh)
	_ = exec.Close()

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
