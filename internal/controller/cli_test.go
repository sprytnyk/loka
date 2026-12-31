package controller

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/sprytnyk/loka/internal/transfer"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		args    []string
		command string
		paths   []string
		to      string
		code    int
	}{
		{nil, "serve", nil, "", -1},
		{[]string{"me"}, "me", nil, "", -1},
		{[]string{"me", "extra"}, "", nil, "", 2},
		{[]string{"s", "a", "--to", "h"}, "send", []string{"a"}, "h", -1},
		{[]string{"s", "--stdin", "--to", "h"}, "send", nil, "h", -1},
		{[]string{"s"}, "", nil, "", 2},
		{[]string{"r"}, "receive", nil, "", -1},
		{[]string{"r", "extra"}, "", nil, "", 2},
		{[]string{"r", "--stdin"}, "", nil, "", 2},
		{[]string{"send", "a", "--to", "h", "b"}, "send", []string{"a", "b"}, "h", -1},
		{[]string{"--to=h", "send", "a"}, "send", []string{"a"}, "h", -1},
		{[]string{"send", "--stdin", "--to", "h"}, "send", nil, "h", -1},
		{[]string{"send", "--stdin"}, "", nil, "", 2},
		{[]string{"send", "--stdin", "--to", "h", "a"}, "", nil, "", 2},
		{[]string{"receive", "--stdin"}, "", nil, "", 2},
		{[]string{"send", "--to", "h", "--", "-dash", "--to"}, "send", []string{"-dash", "--to"}, "h", -1},
		{[]string{"share", "x", "--port", "0"}, "share", []string{"x"}, "", -1},
		{[]string{"--version"}, "", nil, "", -1},
		{[]string{"-h"}, "", nil, "", 0},
		{[]string{"file.txt"}, "", nil, "", 2},
		{[]string{"s", "a"}, "send", []string{"a"}, "", -1},
		{[]string{"s", "a", "--to="}, "", nil, "", 2},
		{[]string{"s", "a", "--id="}, "", nil, "", 2},
		{[]string{"s", "a", "--id", "ABC", "--device", "laptop"}, "", nil, "", 2},
		{[]string{"s", "a", "--device", "laptop", "--to", "h"}, "", nil, "", 2},
		{[]string{"s", "a", "--peer-port", "45000"}, "", nil, "", 2},
		{[]string{"devices", "--id", "ABC"}, "", nil, "", 2},
		{[]string{"me", "--to", "h"}, "", nil, "", 2},
		{[]string{"me", "--no-browser"}, "", nil, "", 2},
		{[]string{"forget", "x", "--port", "1"}, "", nil, "", 2},
		{[]string{"receive", "--address", "h"}, "", nil, "", 2},
		{[]string{"--to", "h"}, "", nil, "", 2},
		{[]string{"serve", "--no-browser", "--port", "0"}, "serve", nil, "", -1},
		{[]string{"share"}, "", nil, "", 2},
		{[]string{"devices", "x"}, "", nil, "", 2},
		{[]string{"forget", "my laptop"}, "forget", []string{"my laptop"}, "", -1},
		{[]string{"forget"}, "", nil, "", 2},
		{[]string{"forget", "a", "b"}, "", nil, "", 2},
		{[]string{"--bogus"}, "", nil, "", 2},
		{[]string{"--port", "65536"}, "", nil, "", 2},
		{[]string{"send", "a", "--to", "h", "--peer-port", "0"}, "", nil, "", 2},
	} {
		o, code := parse(c.args, io.Discard, io.Discard)
		if code != c.code || code == -1 && (o.command != c.command || !slices.Equal(o.paths, c.paths) || o.to != c.to) {
			t.Errorf("%q: got %q %q to=%q code %d", c.args, o.command, o.paths, o.to, code)
		}
	}
}

func TestSendTargetFlags(t *testing.T) {
	o, code := parse([]string{"s", "file", "--device", "my laptop"}, io.Discard, io.Discard)
	if code != -1 || o.device != "my laptop" {
		t.Fatalf("--device: got %+v, exit code %d", o, code)
	}
	o, code = parse([]string{"s", "--stdin", "--id", "red-fox"}, io.Discard, io.Discard)
	if code != -1 || o.deviceID != "red-fox" || !o.fromStdin {
		t.Fatalf("--id: got %+v, exit code %d", o, code)
	}
}

// TestHelpAndErrorColours checks the rules Python's argparse uses: colour
// only on a terminal or with FORCE_COLOR, and never with NO_COLOR.
func TestHelpAndErrorColours(t *testing.T) {
	app := testCLI(t)
	for _, c := range []struct {
		noColor, forceColor string
		want                bool
	}{
		{"", "", false}, // a buffer is not a terminal
		{"", "1", true},
		{"1", "1", false},
	} {
		t.Setenv("NO_COLOR", c.noColor)
		t.Setenv("FORCE_COLOR", c.forceColor)
		var help, usageErr bytes.Buffer
		app.Run(context.Background(), []string{"serve", "-h"}, nil, &help, &help)
		app.Run(context.Background(), []string{"bogus"}, nil, &usageErr, &usageErr)
		colored := strings.Contains(help.String(), "\x1b[1;34musage:\x1b[0m") &&
			strings.Contains(help.String(), "\x1b[1;36m--port\x1b[0m \x1b[1;33mPORT\x1b[0m") &&
			strings.Contains(usageErr.String(), "loka: \x1b[1;35merror:\x1b[0m \x1b[35munknown command \"bogus\"\x1b[0m")
		plain := !strings.Contains(help.String()+usageErr.String(), "\x1b[")
		if c.want && !colored || !c.want && !plain {
			t.Errorf("NO_COLOR=%q FORCE_COLOR=%q: help %q, error %q", c.noColor, c.forceColor, help.String(), usageErr.String())
		}
	}
}

func TestProgressLineColours(t *testing.T) {
	for _, tc := range []struct {
		name, noColor, forceColor string
		wantColour                bool
	}{
		{name: "redirected"},
		{name: "forced", forceColor: "1", wantColour: true},
		{name: "disabled", noColor: "1", forceColor: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			t.Setenv("FORCE_COLOR", tc.forceColor)
			var out bytes.Buffer
			line := progressLine{stdout: &out, color: colorFor(&out)}
			speed := 312.4
			line.show(transfer.View{Status: transfer.Sending, Progress: 89, SpeedMbps: &speed})
			line.show(transfer.View{Status: transfer.Complete, Progress: 100})
			line.end()

			sending, complete := "sending: 89% at 312.4 Mbps", "complete: 100%"
			padding := strings.Repeat(" ", len(sending)-len(complete))
			if tc.wantColour {
				sending = "\x1b[36m" + sending + "\x1b[0m"
				complete = "\x1b[32m" + complete + "\x1b[0m"
			}
			want := "\r" + sending + "\r" + sending + "\r" + complete + padding + "\r" + complete + "\n"
			if got := out.String(); got != want {
				t.Errorf("progress output = %q, want %q", got, want)
			}
		})
	}
}

// TestHelpGoesToStdout keeps help on standard output, where scripts and
// pagers expect it, and usage errors on standard error.
func TestHelpGoesToStdout(t *testing.T) {
	app := testCLI(t)
	var stdout, stderr bytes.Buffer
	if code := app.Run(context.Background(), []string{"--help"}, nil, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "usage:") || stderr.Len() != 0 {
		t.Fatalf("got %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "me") || !strings.Contains(stdout.String(), "Show this device's name, two-word ID and local addresses.") {
		t.Fatalf("help is missing me command: %q", stdout.String())
	}
	stdout.Reset()
	if code := app.Run(context.Background(), []string{"--bogus"}, nil, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("got %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestHelpListsCommandOptions(t *testing.T) {
	app := testCLI(t)
	t.Setenv("NO_COLOR", "1")
	const sendUsage = "send [options] (PATH... | --stdin)"
	sendFlags := []string{"--device NAME", "--id ID", "--peer-port PORT", "--stdin", "--to ADDRESS"}
	for _, tc := range []struct {
		args  []string
		usage string
		flags []string
	}{
		{[]string{"-h"}, "[command] [options]", []string{"-v, --version"}},
		{[]string{"s", "-h"}, sendUsage, sendFlags},
		{[]string{"--to=example", "send", "file", "--help"}, sendUsage, sendFlags},
		{[]string{"r", "--help"}, "receive [options]", []string{"--port PORT"}},
		{[]string{"serve", "-h"}, "serve [options]", []string{"--no-browser", "--port PORT"}},
		{[]string{"share", "-h"}, "share [options] PATH...", []string{"--address ADDRESS", "--port PORT"}},
		{[]string{"devices", "-h"}, "devices [options]", nil},
		{[]string{"me", "-h"}, "me [options]", nil},
		{[]string{"forget", "-h"}, "forget [options] NAME|ID", nil},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := app.Run(t.Context(), tc.args, nil, &stdout, &stderr)
			if code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit code %d, stderr %q", code, stderr.String())
			}
			help := stdout.String()
			if !strings.HasPrefix(help, "usage: loka "+tc.usage+"\n") {
				t.Fatalf("wrong usage in %q", help)
			}
			_, options, found := strings.Cut(help, "\noptions:\n")
			if !found {
				t.Fatalf("options missing from %q", help)
			}
			var flags []string
			for line := range strings.Lines(options) {
				flag, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
				flags = append(flags, flag)
			}
			if want := append([]string{"-h, --help"}, tc.flags...); !slices.Equal(flags, want) {
				t.Errorf("flags %q, want %q", flags, want)
			}
		})
	}
}

func TestHelpUsageErrorNamesCommand(t *testing.T) {
	app := testCLI(t)
	t.Setenv("NO_COLOR", "1")
	for _, args := range [][]string{{"s"}, {"s", "--bogus"}} {
		var stdout, stderr bytes.Buffer
		code := app.Run(t.Context(), args, nil, &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "usage: loka send [options] (PATH... | --stdin)\n") {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestVersionFlag(t *testing.T) {
	app := testCLI(t)
	for _, flag := range []string{"-v", "--version"} {
		var out bytes.Buffer
		if code := app.Run(t.Context(), []string{flag}, nil, &out, &out); code != 0 || out.String() != "loka dev\n" {
			t.Errorf("%s: got %d %q", flag, code, out.String())
		}
	}
}
