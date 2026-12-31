package controller

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"

	"github.com/sprytnyk/loka/internal/network"
)

// options are the parsed command line.
type options struct {
	command     string
	paths       []string
	to, address string
	device      string
	deviceID    string
	port        int
	peerPort    int
	noBrowser   bool
	fromStdin   bool
}

// parse reads the command line. Options may come before or after paths.
// Help goes to stdout and errors to stderr. It returns a code of 0 or more
// when Loka should exit with it; an empty command means print the version.
func parse(args []string, stdout, stderr io.Writer) (options, int) {
	var o options
	fs := flag.NewFlagSet("loka", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // help and errors are printed below
	fs.StringVar(&o.to, "to", "", "receiver address")
	fs.StringVar(&o.device, "device", "", "remembered device name")
	fs.StringVar(&o.deviceID, "id", "", "remembered device ID from 'loka devices'")
	fs.StringVar(&o.address, "address", "", "local address for the share link (default: all local addresses)")
	fs.IntVar(&o.port, "port", network.DefaultPort, "listening port, or 0 to pick a free port")
	fs.IntVar(&o.peerPort, "peer-port", network.DefaultPort, "receiver port when using --to")
	fs.BoolVar(&o.noBrowser, "no-browser", false, "do not open the browser")
	fs.BoolVar(&o.fromStdin, "stdin", false, "send text read from standard input")
	const versionHelp = "print the version and exit"
	showVersion := fs.Bool("version", false, versionHelp)
	fs.BoolVar(showVersion, "v", false, versionHelp)

	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			cmd := findCommand(positional)
			if errors.Is(err, flag.ErrHelp) {
				printHelp(stdout, fs, cmd)
				return o, 0
			}
			printUsageError(stderr, cmd, err.Error())
			return o, 2
		}
		rest := fs.Args()
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		positional, args = append(positional, rest[0]), rest[1:]
	}
	if *showVersion {
		return o, -1
	}

	o.command = "serve"
	cmd := findCommand(positional)
	if cmd != nil {
		o.command, positional = cmd.name, positional[1:]
	}
	o.paths = positional
	if err := o.validate(cmd, fs); err != nil {
		printUsageError(stderr, cmd, err.Error())
		return o, 2
	}
	return o, -1
}

func (o options) validate(cmd *command, fs *flag.FlagSet) error {
	allowed := commands[0].flags // serve
	if cmd != nil {
		allowed = cmd.flags
	}
	provided := map[string]bool{}
	destinations := 0
	var unknown string
	fs.Visit(func(f *flag.Flag) {
		provided[f.Name] = true
		switch f.Name {
		case "to", "device", "id":
			destinations++
		}
		if !slices.Contains(allowed, f.Name) && unknown == "" {
			unknown = f.Name
		}
	})
	if unknown != "" {
		return fmt.Errorf("%s takes no --%s option", o.command, unknown)
	}
	switch {
	case o.port < 0 || o.port > 65535:
		return errors.New("--port must be between 0 and 65535")
	case o.peerPort < 1 || o.peerPort > 65535:
		return errors.New("--peer-port must be between 1 and 65535")
	case destinations > 1:
		return errors.New("use only one of --to ADDRESS, --device NAME and --id ID")
	case provided["to"] && o.to == "":
		return errors.New("--to needs an address")
	case provided["device"] && o.device == "":
		return errors.New("--device needs a name")
	case provided["id"] && o.deviceID == "":
		return errors.New("--id needs an ID")
	case provided["peer-port"] && o.to == "":
		return errors.New("--peer-port requires --to ADDRESS")
	case o.command == "send" && !o.fromStdin && len(o.paths) == 0:
		return errors.New("send needs paths or --stdin")
	case o.fromStdin && len(o.paths) > 0:
		return errors.New("send takes either paths or --stdin")
	case o.fromStdin && destinations == 0:
		return errors.New("--stdin requires --to ADDRESS, --device NAME or --id ID")
	case o.command == "share" && len(o.paths) == 0:
		return errors.New("share needs one or more paths")
	case o.command == "forget" && len(o.paths) != 1:
		return errors.New("forget needs the name or ID of one device")
	case cmd == nil && len(o.paths) > 0:
		return fmt.Errorf("unknown command %q", o.paths[0])
	case o.command != "send" && o.command != "share" && o.command != "forget" && len(o.paths) > 0:
		return fmt.Errorf("%s takes no paths", o.command)
	}
	return nil
}
