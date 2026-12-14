// Command excaly is the excaly command-line entry point.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dbrmbota/excaly/internal/cli"
)

var (
	version = "dev"
	commit  = "dev"
	date    = "dev"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := cli.ExecuteContext(ctx, cli.BuildInfo{Version: version, Commit: commit, Date: date})
	stop()
	if code := cli.ExitCode(err); code != 0 {
		os.Exit(code)
	}
}
