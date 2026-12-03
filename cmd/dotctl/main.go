// Command dotctl manages dotfiles and packages declaratively.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dotctl/dotctl/internal/cli"
)

func main() {
	os.Exit(run())
}

// run is main without the os.Exit call, so testscript can invoke the real
// command tree in-process.
func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Stdin)
}
