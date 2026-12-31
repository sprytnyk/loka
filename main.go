// Command loka shares files, directories and text with computers and phones
// on the same local network.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/sprytnyk/loka/internal/controller"
	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	app := controller.New(version, repository.OpenDefault, network.Discover)
	code := app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
