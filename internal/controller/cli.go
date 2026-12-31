package controller

import (
	"context"
	"fmt"
	"io"

	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/trust"
)

type Controller struct {
	version  string
	open     func() (*trust.Store, error)
	discover service.Discover
}

func New(version string, open func() (*trust.Store, error), discover service.Discover) Controller {
	return Controller{version: version, open: open, discover: discover}
}

func (c Controller) Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, code := parse(args, stdout, stderr)
	if code >= 0 {
		return code
	}
	var err error
	switch o.command {
	case "":
		fmt.Fprintln(stdout, "loka", c.version)
	case "serve":
		err = c.serve(ctx, o, stdout)
	case "send":
		err = c.send(ctx, o, stdin, stdout)
	case "receive":
		err = c.receive(ctx, o, stdin, stdout)
	case "devices":
		err = c.devices(ctx, stdout)
	case "me":
		err = c.me(stdout)
	case "share":
		err = c.share(ctx, o, stdout)
	case "forget":
		err = c.forget(o.paths[0], stdout)
	}
	if err != nil {
		printError(stderr, err.Error())
		return 1
	}
	return 0
}
