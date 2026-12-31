package controller

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

type command struct {
	name, alias string
	summary     string
	arguments   string
	flags       []string
	details     string
}

// commands are the commands loka knows, in the order help lists them.
var commands = []command{
	{
		name:    "serve",
		summary: "Open Loka in your browser. This is the default command.",
		flags:   []string{"no-browser", "port"},
	},
	{
		name:      "send",
		alias:     "s",
		summary:   "Send files, directories or text to another device.",
		arguments: "(PATH... | --stdin)",
		flags:     []string{"device", "id", "peer-port", "stdin", "to"},
		details:   "Run without a destination to pick a device.\nWith --stdin, use --to, --id or --device to choose where to send the text.",
	},
	{
		name:    "receive",
		alias:   "r",
		summary: "Show this device's name and two-word ID, then wait for transfers.",
		flags:   []string{"port"},
	},
	{name: "devices", summary: "List devices running Loka on the same network."},
	{name: "me", summary: "Show this device's name, two-word ID and local addresses."},
	{
		name:      "share",
		summary:   "Print a download link for files or directories.",
		arguments: "PATH...",
		flags:     []string{"address", "port"},
	},
	{name: "forget", summary: "Forget a remembered device.", arguments: "NAME|ID"},
}

func findCommand(positional []string) *command {
	if len(positional) == 0 || positional[0] == "" {
		return nil
	}
	name := positional[0]
	for i := range commands {
		if c := &commands[i]; name == c.name || name == c.alias {
			return c
		}
	}
	return nil
}

// optionArgs names the value each option takes, for help.
var optionArgs = map[string]string{"to": "ADDRESS", "device": "NAME", "id": "ID", "address": "ADDRESS", "port": "PORT", "peer-port": "PORT"}

func usageLine(p painter, cmd *command) string {
	name := "[command]"
	var arguments string
	if cmd != nil {
		name, arguments = cmd.name, cmd.arguments
	}
	line := p.paint(headingColor, "usage:") + " " + p.paint(progColor, "loka") +
		" " + p.paint(commandColor, name) + " " + p.paint(optionColor, "[options]")
	if arguments != "" {
		line += " " + p.paint(argColor, arguments)
	}
	return line
}

// printHelp writes help for cmd, or general help when cmd is nil.
func printHelp(w io.Writer, fs *flag.FlagSet, cmd *command) {
	p := colorFor(w)
	type row struct{ left, plain, help string }
	aliasedOption := func(short, long, help string) row {
		return row{p.paint(optionColor, short) + ", " + p.paint(optionColor, long), short + ", " + long, help}
	}
	optionRows := []row{aliasedOption("-h", "--help", "show this help and exit")}
	var commandRows []row
	var flags []string
	var b strings.Builder
	b.WriteString(usageLine(p, cmd) + "\n\n")
	if cmd == nil {
		b.WriteString("Share files, directories and text with computers and phones on the same local network.\n")
		b.WriteString("Run 'loka COMMAND -h' for command options.\n")
		optionRows = append(optionRows, aliasedOption("-v", "--version", fs.Lookup("version").Usage))
		for _, c := range commands {
			label := c.name
			if c.alias != "" {
				label += " (" + c.alias + ")"
			}
			commandRows = append(commandRows, row{p.paint(commandColor, label), label, c.summary})
		}
	} else {
		flags = cmd.flags
		b.WriteString(cmd.summary + "\n")
		if cmd.details != "" {
			b.WriteString("\n" + cmd.details + "\n")
		}
	}
	for _, name := range flags {
		f := fs.Lookup(name)
		label := "--" + f.Name
		r := row{p.paint(optionColor, label), label, f.Usage}
		if arg := optionArgs[f.Name]; arg != "" {
			r.left += " " + p.paint(argColor, arg)
			r.plain += " " + arg
		}
		if f.DefValue != "" && f.DefValue != "false" {
			r.help += " (default: " + p.paint(defaultColor, f.DefValue) + ")"
		}
		optionRows = append(optionRows, r)
	}
	width := 0
	for _, r := range slices.Concat(commandRows, optionRows) {
		width = max(width, len(r.plain))
	}

	for _, section := range []struct {
		name string
		rows []row
	}{{"commands:", commandRows}, {"options:", optionRows}} {
		if len(section.rows) == 0 {
			continue
		}
		b.WriteString("\n" + p.paint(headingColor, section.name) + "\n")
		for _, r := range section.rows {
			fmt.Fprintf(&b, "  %s%s  %s\n", r.left, strings.Repeat(" ", width-len(r.plain)), r.help)
		}
	}
	io.WriteString(w, b.String())
}

// printError writes an error the way argparse does, in colour when w shows
// it.
func printError(w io.Writer, msg string) {
	p := colorFor(w)
	fmt.Fprintf(w, "loka: %s %s\n", p.paint(errorLabelColor, "error:"), p.paint(errorColor, msg))
}

// printUsageError writes the short usage line and then the error.
func printUsageError(w io.Writer, cmd *command, msg string) {
	fmt.Fprintln(w, usageLine(colorFor(w), cmd))
	printError(w, msg)
}
