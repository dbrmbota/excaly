// Command excaly is the excaly command-line entry point.
package main

import (
	"os"

	"github.com/dbrmbota/excaly/internal/cli"
)

var (
	version = "dev"
	commit  = "dev"
	date    = "dev"
)

func main() {
	if err := cli.Execute(cli.BuildInfo{Version: version, Commit: commit, Date: date}); err != nil {
		os.Exit(1)
	}
}
