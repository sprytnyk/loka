// Command loka shares files, directories and text with computers and phones
// on the same local network.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sprytnyk/loka/internal/desktop"
	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/qr"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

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

// run runs Loka with the given arguments and returns the exit code.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	o, code := parse(args, stdout, stderr)
	if code >= 0 {
		return code
	}
	if o.command == "" {
		fmt.Fprintln(stdout, "loka", version)
		return 0
	}
	var err error
	switch o.command {
	case "serve":
		err = serve(ctx, o, stdout)
	case "send":
		err = sendCommand(ctx, o, stdin, stdout)
	case "receive":
		err = receiveCommand(ctx, o, stdin, stdout)
	case "devices":
		err = devicesCommand(ctx, stdout)
	case "me":
		err = meCommand(stdout)
	case "share":
		err = shareCommand(ctx, o, stdout)
	case "forget":
		err = forgetCommand(o.paths[0], stdout)
	}
	if err != nil {
		printError(stderr, err.Error())
		return 1
	}
	return 0
}

func deviceLabel(name string, store *trust.Store) string {
	label := displayPeerName(name)
	if store != nil {
		label += "  ID: " + trust.Nickname(store.ID)
	}
	return label
}

func meCommand(w io.Writer) error {
	store, err := openTrust()
	fmt.Fprintln(w, deviceLabel(hostname(), store))
	printAddresses(w, network.LocalAddresses())
	return err
}

func printAddresses(w io.Writer, addresses []string) {
	if len(addresses) == 0 {
		fmt.Fprintln(w, "No local addresses found.")
	}
	for _, address := range addresses {
		fmt.Fprintln(w, address)
	}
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
	fail := func(format string, a ...any) (options, int) {
		printUsageError(stderr, cmd, fmt.Sprintf(format, a...))
		return o, 2
	}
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
		return fail("%s takes no --%s option", o.command, unknown)
	}
	switch {
	case o.port < 0 || o.port > 65535:
		return fail("--port must be between 0 and 65535")
	case o.peerPort < 1 || o.peerPort > 65535:
		return fail("--peer-port must be between 1 and 65535")
	case o.command == "send" && destinations > 1:
		return fail("use only one of --to ADDRESS, --device NAME and --id ID")
	case o.command == "send" && provided["to"] && o.to == "":
		return fail("--to needs an address")
	case provided["device"] && o.device == "":
		return fail("--device needs a name")
	case provided["id"] && o.deviceID == "":
		return fail("--id needs an ID")
	case o.command == "send" && provided["peer-port"] && o.to == "":
		return fail("--peer-port requires --to ADDRESS")
	case o.command == "send" && !o.fromStdin && len(o.paths) == 0:
		return fail("send needs paths or --stdin")
	case o.fromStdin && len(o.paths) > 0:
		return fail("send takes either paths or --stdin")
	case o.fromStdin && destinations == 0:
		return fail("--stdin requires --to ADDRESS, --device NAME or --id ID")
	case o.command == "share" && len(o.paths) == 0:
		return fail("share needs one or more paths")
	case o.command == "forget" && len(o.paths) != 1:
		return fail("forget needs the name or ID of one device")
	case cmd == nil && len(o.paths) > 0:
		return fail("unknown command %q", o.paths[0])
	case o.command != "send" && o.command != "share" && o.command != "forget" && len(o.paths) > 0:
		return fail("%s takes no paths", o.command)
	}
	return o, -1
}

// hostname names this device for other devices.
func hostname() string {
	if name, err := os.Hostname(); err == nil && name != "" {
		return name
	}
	return "Loka"
}

// listenOn opens the listening port, with a hint when it is taken. Port 0
// picks a free one.
func listenOn(port int) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if network.AddressInUse(err) {
		return nil, 0, fmt.Errorf("port %d is already in use. Stop the other program, or run with --port 0 to pick a free port", port)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("could not listen on port %d: %w", port, err)
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

// configDir holds this device's identity and the devices it remembers,
// beside the settings of other sprytnyk.dev apps.
var configDir = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("could not find the settings directory: %w", err)
	}
	return filepath.Join(dir, "sprytnyk.dev", "Loka"), nil
}

// openTrust reads this device's identity, making one the first time.
func openTrust() (*trust.Store, error) {
	dir, err := configDir()
	if err != nil {
		return nil, err
	}
	return trust.Open(dir)
}

// startDevice runs the server with discovery, as serve and receive do.
func startDevice(ctx context.Context, name string, port int) (*server.Server, net.Listener, int, error) {
	store, err := openTrust()
	if err != nil {
		return nil, nil, 0, err
	}
	ln, port, err := listenOn(port)
	if err != nil {
		return nil, nil, 0, err
	}
	s := server.New(name, version)
	s.Trust = store
	s.Devices = network.New(network.Announcement{ID: store.ID, Name: name, Port: port})
	s.Devices.Start(ctx)
	return s, ln, port, nil
}

func serve(ctx context.Context, o options, stdout io.Writer) error {
	s, ln, port, err := startDevice(ctx, hostname(), o.port)
	if err != nil {
		return err
	}
	defer s.Close()
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	fmt.Fprintf(stdout, "Loka %s is running at %s (Ctrl+C to stop)\n", version, url)
	if !o.noBrowser {
		if err := desktop.OpenBrowser(url); err != nil {
			fmt.Fprintf(stdout, "Open %s in your browser.\n", url)
		}
	}
	return s.Serve(ctx, ln)
}

func sendCommand(ctx context.Context, o options, stdin io.Reader, stdout io.Writer) error {
	var entries []transfer.Entry
	var items []string
	var size int64
	var text string
	var err error
	if o.fromStdin {
		text, err = readTextInput(stdin)
	} else {
		entries, items, size, err = transfer.Collect(o.paths)
	}
	if err != nil {
		return err
	}
	store, err := openTrust()
	if err != nil {
		return err
	}
	peer, saved, err := sendTarget(ctx, o, store, stdin, stdout)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name := displayPeerName(peer.Name)
	var t *transfer.Transfer
	if o.fromStdin {
		t = transfer.NewText(transfer.Outgoing, name, text, transfer.Pairing)
	} else {
		t = transfer.New(transfer.Outgoing, name, items, size, transfer.Pairing)
	}
	stop := context.AfterFunc(ctx, t.Stop)
	defer stop()
	go func() { t.Finish(sendToTarget(t, entries, store, peer, saved)) }()
	v := follow(context.Background(), t, stdout)
	if v.Status != transfer.Complete {
		return errors.New(cmp.Or(v.Error, string(v.Status)))
	}
	if v.NewDevice && peer.ID != "" {
		devices, _ := store.Devices()
		id := trust.Nickname(peer.ID)
		if device, err := rememberedTarget(devices, "", id); err == nil && device.ID == peer.ID {
			fmt.Fprintf(stdout, "Use --id %s to send to %s again.\n", id, name)
		}
	}
	return nil
}

func readTextInput(stdin io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(stdin, transfer.MaxText+1))
	if err != nil {
		return "", fmt.Errorf("could not read standard input: %w", err)
	}
	switch {
	case len(data) == 0:
		return "", errors.New("standard input is empty")
	case len(data) > transfer.MaxText:
		return "", errors.New("the text is longer than 1 MB. Send it as a file instead")
	case !utf8.Valid(data):
		return "", errors.New("standard input must be UTF-8 text")
	}
	return string(data), nil
}

type progressLine struct {
	stdout io.Writer
	color  painter
	label  string
}

func (p *progressLine) show(v transfer.View) {
	label := progressLabel(v)
	if label == p.label {
		return
	}
	shown := p.color.transferStatus(v.Status, label)
	fmt.Fprintf(p.stdout, "\r%s%s\r%s", shown, strings.Repeat(" ", max(0, len(p.label)-len(label))), shown)
	p.label = label
}

func (p *progressLine) end() {
	if p.label != "" {
		fmt.Fprintln(p.stdout)
		p.label = ""
	}
}

func progressLabel(v transfer.View) string {
	return fmt.Sprintf("%s: %d%%", v.Status, v.Progress) + speedAndTime(v)
}

// speedAndTime says how fast a transfer goes and how long it has taken.
func speedAndTime(v transfer.View) string {
	var s string
	if v.SpeedMbps != nil {
		s += fmt.Sprintf(" at %.1f Mbps", *v.SpeedMbps)
	}
	if v.ElapsedSeconds != nil {
		s += fmt.Sprintf(" in %s", (time.Duration(*v.ElapsedSeconds) * time.Second).String())
	}
	return s
}

// follow prints a transfer's progress until it ends.
func follow(ctx context.Context, t *transfer.Transfer, stdout io.Writer) transfer.View {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	p := colorFor(stdout)
	line := progressLine{stdout: stdout, color: p}
	defer line.end()
	warned, coded := false, false
	for {
		v := t.View()
		// An incoming offer already said both when it was shown.
		if t.Direction == transfer.Outgoing && v.NewDevice && !warned {
			warned = true
			line.end()
			fmt.Fprintf(stdout, "%s is a new device, not seen before. Make sure it's the one you meant.\n", v.Name)
		}
		if t.Direction == transfer.Outgoing && v.Code != "" && !coded {
			coded = true
			line.end()
			fmt.Fprintf(stdout, "Pairing code %s. Check that the receiver shows the same.\n", p.paint("1", v.Code))
		}
		line.show(v)
		if v.Status.Final() {
			return v
		}
		select {
		case <-ctx.Done():
			return t.View()
		case <-ticker.C:
		}
	}
}

func receiveCommand(ctx context.Context, o options, stdin io.Reader, stdout io.Writer) error {
	name := hostname()
	s, ln, port, err := startDevice(ctx, name, o.port)
	if err != nil {
		return err
	}
	defer s.Close()
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, ln) }()
	fmt.Fprintln(stdout, deviceLabel(name, s.Trust))
	fmt.Fprintf(stdout, "Loka %s is waiting for transfers on port %d (Ctrl+C to stop)\n\n", version, port)
	if addresses := network.LocalAddresses(); len(addresses) > 0 {
		fmt.Fprintln(stdout, "To send from a phone, open this in its browser:")
		printLinks(stdout, s.Trust, addresses, port, "/#r="+s.ReceiveToken)
	}
	return receiveLoop(ctx, s, stdin, stdout, served)
}

// receiveLoop asks about one offer at a time while the transfers already
// accepted keep going. Only this loop writes to stdout. Live progress waits
// while a prompt is open, and other news shows above the prompt. It returns
// when ctx ends or the server stops.
func receiveLoop(ctx context.Context, s *server.Server, stdin io.Reader, stdout io.Writer, served <-chan error) error {
	p := colorFor(stdout)
	running := receiving{line: progressLine{stdout: stdout, color: p}}
	defer running.line.end()
	answers := make(chan string)
	go func() {
		r := bufio.NewReader(stdin)
		for {
			line, err := readLine(r)
			if err != nil {
				close(answers)
				return
			}
			answers <- line
		}
	}()
	told := map[string]bool{} // refusals and warnings already printed
	// news returns what happened since the last look: transfers that ended,
	// text that arrived, refusals and warnings. With live, a transfer running
	// alone also shows its progress.
	news := func(live bool) []byte {
		var b bytes.Buffer
		running.update(&b, live)
		for _, t := range s.Transfers.All() {
			if t.Direction != transfer.Incoming {
				continue
			}
			if t.Kind == transfer.Text {
				if text := t.Text(); text != "" {
					heading := escapeTerminalControls(sender(t)) + " sent text:"
					fmt.Fprintf(&b, "\n%s\n%s\n", p.paint("1", heading), escapeTerminalControls(text))
					t.Dismiss()
					continue
				}
			}
			// Offers from Lokas that failed before the person saw them: a
			// refused device, or a pairing that didn't finish.
			if t.DeviceID == "" || t.Destination() != "" || told[t.ID] {
				continue
			}
			if v := t.View(); v.Status == transfer.Failed {
				told[t.ID] = true
				fmt.Fprintf(&b, "\nRefused a transfer from %s: %s\n", v.Name, v.Error)
			}
		}
		if w := s.Warning(); w != "" && !told[w] {
			told[w] = true
			fmt.Fprintf(&b, "\n%s\n", w)
		}
		return b.Bytes()
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return <-served
		case err := <-served:
			return err
		case <-ticker.C:
		}
		if b := news(true); len(b) > 0 {
			running.line.end()
			stdout.Write(b)
		}
		t := firstWaiting(s)
		if t == nil {
			continue
		}
		running.line.end() // no live progress until the person answers
		told[t.ID] = true  // answerOffer says how it ends
		skipStaleAnswer(stdin, answers)
		v := t.View()
		var heading string
		if t.Kind == transfer.Text {
			heading = fmt.Sprintf("\n%s wants to send text.\n", escapeTerminalControls(sender(t)))
		} else {
			heading = fmt.Sprintf("\n%s wants to send: %s\n", sender(t), strings.Join(t.Items, ", "))
			if v.AtItemLimit {
				heading += fmt.Sprintf("Only the first %d names are shown. There may be more items.\n", len(t.Items))
			}
		}
		if v.Code != "" {
			heading += fmt.Sprintf("Pairing code %s. Check that the sender shows the same.\n", p.paint("1", v.Code))
		}
		io.WriteString(stdout, heading)
		// News above the prompt pushes the offer up, so it shows again.
		newsAbove := func() []byte {
			if b := news(false); len(b) > 0 {
				return append(b, heading...)
			}
			return nil
		}
		accepted, ok := answerOffer(ctx, s, t, answers, stdout, newsAbove)
		if !ok {
			return <-served
		}
		if accepted {
			running.add(ctx, stdout, t)
		}
	}
}

// receiving holds the transfers accepted in the terminal until they end.
// A transfer on its own shows live progress. When several run, each prints
// a line as it starts and ends instead, so they don't overwrite each other.
type receiving struct {
	line    progressLine
	running []runningTransfer
}

type runningTransfer struct {
	t       *transfer.Transfer
	release func() bool // cancels stopping t on quit, once t has ended
}

// add starts following t, and stops t when ctx ends.
func (r *receiving) add(ctx context.Context, w io.Writer, t *transfer.Transfer) {
	if len(r.running) > 0 {
		fmt.Fprintf(w, "Receiving: %s\n", receivedWhat(t.View()))
	}
	r.running = append(r.running, runningTransfer{t, context.AfterFunc(ctx, t.Stop)})
}

// update writes to w which transfers ended. With live, a transfer running
// alone also shows its progress.
func (r *receiving) update(w io.Writer, live bool) {
	shown := live && len(r.running) == 1
	kept := r.running[:0]
	for _, rt := range r.running {
		v := rt.t.View()
		if shown {
			r.line.show(v)
		}
		if !v.Status.Final() {
			kept = append(kept, rt)
			continue
		}
		rt.release()
		if line := finishLine(v, !shown); line != "" {
			fmt.Fprintln(w, line)
		}
	}
	clear(r.running[len(kept):])
	r.running = kept
}

// finishLine says how an accepted transfer ended. Received text gets no
// line, because the loop prints the text itself. With summary, saved files
// also get the average speed and time, since no progress line showed them.
func finishLine(v transfer.View, summary bool) string {
	what := receivedWhat(v)
	switch {
	case v.Status == transfer.Complete && v.Kind == transfer.Text:
		return ""
	case v.Status == transfer.Complete && summary:
		return "Saved: " + what + speedAndTime(v)
	case v.Status == transfer.Complete:
		return "Saved: " + what
	case v.Error != "":
		return fmt.Sprintf("Not received: %s. %s.", what, escapeTerminalControls(v.Error))
	}
	return "Not received: " + what
}

func receivedWhat(v transfer.View) string {
	if v.Kind == transfer.Text {
		return "text"
	}
	return escapeTerminalControls(strings.Join(v.Items, ", "))
}

// escapeTerminalControls lets the terminal show incoming text without
// interpreting it as commands. Keep tabs and line breaks for readability.
func escapeTerminalControls(text string) string {
	var display strings.Builder
	display.Grow(len(text))
	for _, r := range text {
		if !unicode.IsControl(r) || r == '\n' || r == '\t' {
			display.WriteRune(r)
		} else {
			quoted := strconv.QuoteRune(r)
			display.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return display.String()
}

// maxAnswer is how much of a line readLine keeps, well past the longest
// path a system allows.
const maxAnswer = 64 << 10

// readLine reads a line of any length, keeping at most maxAnswer bytes of
// it. A longer line is then an answer like any other, which fails as a
// directory, rather than the end of all answers.
func readLine(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, more, err := r.ReadLine()
		if err != nil {
			return "", err
		}
		line = append(line, part[:min(len(part), maxAnswer-len(line))]...)
		if !more {
			return string(line), nil
		}
	}
}

// answerOffer asks whether to accept text or where to save files, and
// reports whether t was accepted. When ctx ends, it stops t and returns
// false for ok. While it waits, it prints whatever news returns above the
// prompt. news may be nil.
func answerOffer(ctx context.Context, s *server.Server, t *transfer.Transfer, answers <-chan string, stdout io.Writer, news func() []byte) (accepted, ok bool) {
	textOffer := t.Kind == transfer.Text
	lastDestination := s.LastDestination()
	if lastDestination == "" {
		lastDestination = "."
	}
	prompt := fmt.Sprintf("Destination directory [%s] (Enter to use, n to decline): ", escapeTerminalControls(lastDestination))
	if textOffer {
		prompt = "Accept text? [y/N] "
	}
	var tick <-chan time.Time
	if news != nil {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	for {
		fmt.Fprint(stdout, prompt)
		var answer string
		var answered bool
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				t.Stop()
				return false, false
			case <-t.Context().Done():
				fmt.Fprintln(stdout)
				fmt.Fprintln(stdout, offerEnded(t))
				return false, true
			case answer, answered = <-answers:
				waiting = false
			case <-tick:
				if b := news(); len(b) > 0 {
					io.WriteString(stdout, clearPrompt(stdout))
					stdout.Write(b)
					fmt.Fprint(stdout, prompt)
				}
			}
		}
		if !answered {
			t.Stop()
			fmt.Fprintln(stdout, "Declined.")
			return false, true
		}
		answer = strings.TrimSpace(answer)
		if !textOffer {
			switch strings.ToLower(answer) {
			case "":
				answer = lastDestination
			case "n":
				answer = ""
			}
		}
		if textOffer {
			switch strings.ToLower(answer) {
			case "n", "no":
				answer = ""
			case "", "y", "yes":
			default:
				fmt.Fprintln(stdout, "Answer yes or no.")
				continue
			}
		}
		if answer == "" {
			t.Stop()
			fmt.Fprintln(stdout, "Declined.")
			return false, true
		}
		var destination string
		if !textOffer {
			dir, err := server.ExistingDir(answer)
			if err != nil {
				fmt.Fprintln(stdout, err)
				continue
			}
			destination = dir
		}
		if !s.Accept(t, destination) {
			fmt.Fprintln(stdout, offerEnded(t))
			return false, true
		}
		return true, true
	}
}

// clearPrompt returns the characters that remove the open prompt from its
// line, so news can print there. On a terminal, they erase the line.
// Elsewhere, a line break starts the news on the next line. On a terminal,
// letters the person typed but didn't send disappear from view, but Enter
// still sends them.
func clearPrompt(stdout io.Writer) string {
	if f, ok := stdout.(*os.File); ok && isTerminal(f) && os.Getenv("TERM") != "dumb" {
		return "\r\x1b[K"
	}
	return "\n"
}

// skipStaleAnswer drops an early answer typed at the terminal. A pipe or
// file can supply each answer ahead of its prompt.
func skipStaleAnswer(stdin io.Reader, answers <-chan string) {
	f, ok := stdin.(*os.File)
	if !ok || !isTerminalInput(f) {
		return
	}
	select {
	case <-answers:
	default:
	}
}

// offerEnded says why an offer ended before it was accepted.
func offerEnded(t *transfer.Transfer) string {
	if err := t.View().Error; err != "" {
		return err + "."
	}
	return "The sender cancelled."
}

// sender names who offers t, and warns when it comes from a device Loka
// hasn't seen before.
func sender(t *transfer.Transfer) string {
	switch {
	case t.Browser:
		return "A browser at " + t.Peer
	case t.NewDevice():
		return t.Peer + " (new device, not seen before)"
	}
	return t.Peer
}

func firstWaiting(s *server.Server) *transfer.Transfer {
	for _, t := range s.Transfers.All() {
		if t.Direction == transfer.Incoming && t.Status() == transfer.Waiting {
			return t
		}
	}
	return nil
}

func devicesCommand(ctx context.Context, stdout io.Writer) error {
	peers, err := discoverPeers(ctx, transfer.RandomToken(16))
	if err != nil {
		return err
	}
	if len(peers) == 0 {
		fmt.Fprintln(stdout, "No devices found.")
		return nil
	}
	store, _ := openTrust()
	labels := peerLabels(ctx, store, peers)
	for i, p := range peers {
		printPeer(stdout, p, labels[i])
	}
	return nil
}

// rememberedLabel connects to a device that announces a remembered ID, as
// anyone can, and labels it by the certificate it shows.
func rememberedLabel(ctx context.Context, store *trust.Store, p network.Peer) string {
	reached, known := checkRemembered(ctx, store, p.ID, p.Host, p.Port)
	switch {
	case !reached:
		return "  (remembered ID, could not check it)"
	case known:
		return "  (remembered, ID " + trust.Nickname(p.ID) + ")"
	}
	return "  (not the remembered device: another device may be posing as it)"
}

// checkRemembered connects to host:port and says whether it answered, and
// whether it showed the remembered certificate of the device with this ID.
func checkRemembered(ctx context.Context, store *trust.Store, id, host string, port int) (reached, known bool) {
	var standing trust.Standing
	var shown string
	config := store.ClientConfig(func(shownID, fingerprint string) error {
		shown = shownID
		var err error
		standing, _, err = store.Check(shownID, fingerprint)
		return err
	})
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 2 * time.Second}, Config: config}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false, false
	}
	conn.Close()
	return true, shown == id && standing == trust.Known
}

// forgetCommand forgets the remembered device with this ID or nickname, or
// every one with this name, so a new certificate of theirs is trusted on
// the next transfer.
func forgetCommand(nameOrID string, stdout io.Writer) error {
	store, err := openTrust()
	if err != nil {
		return err
	}
	forgotten, err := store.ForgetChosen(func(devices []trust.Device) ([]trust.Device, error) {
		return devicesToForget(devices, nameOrID)
	})
	if err != nil {
		return err
	}
	switch len(forgotten) {
	case 0:
		return fmt.Errorf("no remembered device has the name or ID %q", nameOrID)
	case 1:
		fmt.Fprintf(stdout, "Forgot %s.\n", forgotten[0].Name)
	default:
		fmt.Fprintf(stdout, "Forgot %d devices named %s.\n", len(forgotten), nameOrID)
	}
	return nil
}

// devicesToForget picks the devices loka forget NAME|ID means. A full ID
// picks that device alone. A nickname picks one device only when no other
// device has it as nickname or name, since nicknames can repeat and
// anyone can pick a name. Otherwise a name picks every device with it.
// When it can't tell which device is meant, it forgets none and lists
// them by full ID instead.
func devicesToForget(devices []trust.Device, nameOrID string) ([]trust.Device, error) {
	if i := slices.IndexFunc(devices, func(d trust.Device) bool { return d.ID == nameOrID }); i >= 0 {
		return devices[i : i+1], nil
	}
	byNickname := func(d trust.Device) bool { return trust.MatchesID(d.ID, nameOrID) }
	matches := slices.DeleteFunc(slices.Clone(devices), func(d trust.Device) bool { return !byNickname(d) && d.Name != nameOrID })
	if len(matches) == 1 || !slices.ContainsFunc(matches, byNickname) {
		return matches, nil
	}
	var list strings.Builder
	for _, d := range matches {
		fmt.Fprintf(&list, "\n  %s  %s", displayPeerName(d.Name), d.ID)
	}
	return nil, fmt.Errorf("%q matches more than one remembered device, so Loka forgot none. Forget one by its full ID:%s", nameOrID, list.String())
}

func shareCommand(ctx context.Context, o options, stdout io.Writer) error {
	addresses := network.LocalAddresses()
	if o.address != "" {
		addresses = []string{o.address}
	}
	if len(addresses) == 0 {
		return errors.New("could not find a local address; give one with --address")
	}
	link, err := transfer.NewLink(o.paths)
	if err != nil {
		return err
	}
	store, err := openTrust()
	if err != nil {
		return err
	}
	ln, port, err := listenOn(o.port)
	if err != nil {
		return err
	}
	s := server.New(hostname(), version)
	s.Trust = store
	s.OnlyLinks = true
	s.Transfers.Add(link)
	fmt.Fprintln(stdout, "Open this on a phone or in a browser:")
	printLinks(stdout, store, addresses, port, "/#d="+link.Token)
	pin, err := store.BrowserKeyPin()
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "With curl:")
	for _, address := range addresses {
		fmt.Fprintf(stdout, "curl -kOJ --pinnedpubkey %s %s\n", pin, hostURL("https", address, port, "/download/"+link.Token))
	}
	return s.Serve(ctx, ln)
}

// hostURL is the URL of path on this device at address.
func hostURL(scheme, address string, port int, path string) string {
	return scheme + "://" + net.JoinHostPort(address, strconv.Itoa(port)) + path
}

// printLinks prints path at each address, each under its QR code when
// stdout is a terminal, so a phone can open it by camera. These links are
// plain HTTP: the page there moves the browser to HTTPS, or offers to
// install Loka's certificate first. Someone on the network could change
// that page, so it also prints HTTPS links for phones with the
// certificate, and the certificate's fingerprint to check it by. It warns
// about the addresses where installing the certificate won't help.
func printLinks(stdout io.Writer, store *trust.Store, addresses []string, port int, path string) {
	f, ok := stdout.(*os.File)
	codes := ok && isTerminal(f)
	for i, address := range addresses {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		link := hostURL("http", address, port, path)
		if code, err := qr.Encode(link); codes && err == nil {
			fmt.Fprint(stdout, code.Text())
		}
		fmt.Fprintln(stdout, link)
		fmt.Fprintln(stdout, "Safer, once the phone has Loka's certificate:")
		fmt.Fprintln(stdout, hostURL("https", address, port, path))
	}
	fmt.Fprintln(stdout)
	fingerprint := strings.Fields(store.FingerprintText())
	fmt.Fprintf(stdout, "Loka's certificate fingerprint (SHA-256):\n%s\n%s\n",
		strings.Join(fingerprint[:16], " "), strings.Join(fingerprint[16:], " "))
	for _, problem := range store.AddressProblems(addresses) {
		fmt.Fprintln(stdout, problem)
	}
}
