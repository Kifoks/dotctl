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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(cli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}
