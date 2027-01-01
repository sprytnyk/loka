package controller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
)

func TestPipedAnswerIsKept(t *testing.T) {
	stdin, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer writer.Close()
	destination := t.TempDir()
	answers := make(chan string, 1)
	answers <- destination
	close(answers)
	skipStaleAnswer(stdin, answers)
	if got := <-answers; got != destination {
		t.Fatalf("piped destination %q, want %q", got, destination)
	}
}

func TestReceiveWarnsAtNameLimit(t *testing.T) {
	s, _, out, quit := startReceiveLoop(t)
	names := make([]string, transfer.MaxOfferItems)
	for i := range names {
		names[i] = strconv.Itoa(i) + ".jpg"
	}
	s.Transfers.Add(transfer.New(transfer.Incoming, "phone", names, 100, transfer.Waiting))
	out.wait(t, "Destination directory")
	if err := quit(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Only the first 100 names are shown. There may be more items.\nDestination directory") {
		t.Error("missing warning before accepting an offer at the name limit")
	}
}

func acceptDefaultDestination(t *testing.T, s *service.Session, want string) string {
	t.Helper()
	tr := transfer.New(transfer.Incoming, "sender", []string{"file"}, 1, transfer.Waiting)
	answers := make(chan string, 1)
	answers <- ""
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	if accepted, ok := answerOffer(ctx, s, tr, answers, &out, nil); !accepted || !ok || tr.Destination() != want {
		t.Fatalf("destination = %q, want %q; output %q", tr.Destination(), want, out.String())
	}
	return out.String()
}

func TestReceiveOffersLastDestination(t *testing.T) {
	s := service.NewSession("receiver", nil)
	dir := t.TempDir()
	first := transfer.New(transfer.Incoming, "sender", []string{"first"}, 1, transfer.Waiting)
	if !s.Accept(first, dir) {
		t.Fatal("first offer was not accepted")
	}
	prompt := acceptDefaultDestination(t, s, dir)
	if !strings.Contains(prompt, dir) {
		t.Fatalf("prompt does not show previous directory: %q", prompt)
	}
}

func startReceiveLoop(t *testing.T) (*service.Session, io.Writer, *output, func() error) {
	t.Helper()
	s := service.NewSession("receiver", nil)
	stdin, answer := io.Pipe()
	t.Cleanup(func() { answer.Close() })
	out := &output{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	served := make(chan error, 1)
	returned := make(chan error, 1)
	go func() { returned <- receiveLoop(ctx, s, stdin, out, served) }()
	quit := func() error {
		cancel()
		served <- nil
		return <-returned
	}
	return s, answer, out, quit
}

// TestReceiveAsksWhileReceiving accepts a second offer while the first
// transfer still runs. Progress pauses while the prompt is open, and two
// running transfers print a line as each starts and ends.
func TestReceiveAsksWhileReceiving(t *testing.T) {
	t.Parallel()
	s, answer, out, quit := startReceiveLoop(t)
	dir := t.TempDir()

	first := transfer.New(transfer.Incoming, "laptop", []string{"first"}, 100, transfer.Waiting)
	s.Transfers.Add(first)
	out.wait(t, `laptop wants to send: first\nDestination directory`)
	io.WriteString(answer, dir+"\n")
	out.wait(t, `accepted: 0%`)
	first.Move(transfer.Receiving, transfer.Accepted)
	out.wait(t, `receiving: 0%`)

	second := transfer.New(transfer.Incoming, "phone", []string{"second"}, 100, transfer.Waiting)
	s.Transfers.Add(second)
	prompt := out.wait(t, `(?s)receiving: 0%.*phone wants to send: second\nDestination directory [^\n]*: $`)[0]
	first.Done.Store(50)
	time.Sleep(time.Second) // five ticks that would show 50% if progress didn't pause
	if got := out.String(); !strings.HasSuffix(got, prompt) || first.Status() != transfer.Receiving {
		t.Fatalf("progress cut into the prompt, or first stopped (%s): %q", first.Status(), got)
	}
	io.WriteString(answer, "\n")
	out.wait(t, `decline\): Receiving: second\n$`)
	if !second.Move(transfer.Receiving, transfer.Accepted) {
		t.Fatalf("second is %s, want accepted", second.Status())
	}
	time.Sleep(500 * time.Millisecond)
	if got := out.String(); strings.Contains(got, "50%") {
		t.Fatalf("two running transfers showed live progress: %q", got)
	}

	first.Finish(nil)
	out.wait(t, `Receiving: second\nSaved: first at [\d.]+ Mbps in \d+s\n`)
	second.Done.Store(30)
	out.wait(t, `Saved: first[^\n]*\n\rreceiving: 30%`) // second runs alone again, so it shows live progress
	second.Finish(errors.New("The sender cancelled"))
	out.wait(t, `\rfailed: 30% in 0s\nNot received: second\. The sender cancelled\.\n$`)

	if err := quit(); err != nil {
		t.Fatal(err)
	}
}

// TestReceiveShowsNewsAbovePrompt finishes a transfer and receives phone
// text while an offer waits for an answer. Both show at once, above the
// offer, which shows again.
func TestReceiveShowsNewsAbovePrompt(t *testing.T) {
	t.Parallel()
	s, answer, out, quit := startReceiveLoop(t)

	first := transfer.New(transfer.Incoming, "laptop", []string{"first"}, 100, transfer.Waiting)
	s.Transfers.Add(first)
	out.wait(t, `Destination directory`)
	io.WriteString(answer, t.TempDir()+"\n")
	out.wait(t, `accepted: 0%`)
	first.Move(transfer.Receiving, transfer.Accepted)
	first.Done.Store(100)
	second := transfer.New(transfer.Incoming, "phone", []string{"second"}, 100, transfer.Waiting)
	s.Transfers.Add(second)
	prompt := `Destination directory [^\n]*: `
	out.wait(t, `phone wants to send: second\n`+prompt+`$`)

	first.Finish(nil)
	text := transfer.New(transfer.Incoming, "phone", nil, 5, transfer.Receiving)
	text.Kind = transfer.Text
	s.Transfers.Add(text)
	text.ReceiveText("hello")
	out.wait(t, prompt+`\nSaved: first at [\d.]+ Mbps in 0s\n(\nphone sent text:\nhello\n)?\nphone wants to send: second\n`+prompt+`$`)
	out.wait(t, `phone sent text:\nhello\n\nphone wants to send: second\n`+prompt+`$`)

	io.WriteString(answer, "n\n")
	out.wait(t, prompt+`Declined\.\n$`)
	if err := quit(); err != nil {
		t.Fatal(err)
	}
}

// TestReceiveStopsTransfersOnQuit stops an accepted transfer when Loka
// quits, as Ctrl+C does.
func TestReceiveStopsTransfersOnQuit(t *testing.T) {
	t.Parallel()
	s, answer, out, quit := startReceiveLoop(t)

	tr := transfer.New(transfer.Incoming, "laptop", []string{"file"}, 100, transfer.Waiting)
	s.Transfers.Add(tr)
	out.wait(t, `Destination directory`)
	io.WriteString(answer, t.TempDir()+"\n")
	out.wait(t, `accepted: 0%`)
	if err := quit(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); tr.Status() != transfer.Cancelled; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("status %s after quitting, want cancelled", tr.Status())
		}
	}
}

func TestReceiveDefaultsToCurrentDirectory(t *testing.T) {
	current, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	acceptDefaultDestination(t, service.NewSession("receiver", nil), current)
}

func TestReceiveDeclinesRememberedDestination(t *testing.T) {
	for _, tc := range []struct{ remembered, closed bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		s := service.NewSession("receiver", nil)
		if tc.remembered {
			first := transfer.New(transfer.Incoming, "sender", nil, 1, transfer.Waiting)
			s.Accept(first, t.TempDir())
		}
		next := transfer.New(transfer.Incoming, "sender", nil, 1, transfer.Waiting)
		answers := make(chan string, 1)
		if tc.closed {
			close(answers)
		} else {
			answers <- "n"
		}
		answerOffer(context.Background(), s, next, answers, io.Discard, nil)
		if next.Status() != transfer.Cancelled {
			t.Fatalf("remembered=%v closed=%v: status %s", tc.remembered, tc.closed, next.Status())
		}
	}
}

func TestTextAnswers(t *testing.T) {
	for _, test := range []struct {
		answer          string
		accept, invalid bool
	}{
		{"", false, false},
		{"n", false, false},
		{" NO ", false, false},
		{"y", true, false},
		{" YES ", true, false},
		{"maybe", false, true},
	} {
		dir, accept, err := parseAnswer(test.answer, true, transfer.Text, ".")
		if dir != "" || accept != test.accept || (err != nil) != test.invalid {
			t.Errorf("%q: dir %q, accepted %v, error %v", test.answer, dir, accept, err)
		}
	}
}

func TestBrowserAcceptAdvancesTerminal(t *testing.T) {
	t.Parallel()
	s, answer, out, quit := startReceiveLoop(t)
	defer quit()
	first := transfer.New(transfer.Incoming, "one", []string{"first"}, 1, transfer.Waiting)
	second := transfer.New(transfer.Incoming, "two", []string{"second"}, 1, transfer.Waiting)
	s.Transfers.Add(first)
	s.Transfers.Add(second)
	out.wait(t, "one wants to send: first\nDestination directory")
	if !s.Accept(first, t.TempDir()) {
		t.Fatal("browser could not accept")
	}
	out.wait(t, "two wants to send: second\nDestination directory")
	io.WriteString(answer, "n\n")
	out.wait(t, "Declined")
	if first.Status() != transfer.Accepted || second.Status() != transfer.Cancelled {
		t.Fatalf("first %s, second %s", first.Status(), second.Status())
	}
}

func TestLateTerminalAnswerKeepsBrowserAcceptance(t *testing.T) {
	for _, tc := range []struct {
		answer string
		closed bool
	}{{answer: "n"}, {answer: ""}, {closed: true}} {
		s := service.NewSession("receiver", nil)
		tr := transfer.New(transfer.Incoming, "one", []string{"first"}, 1, transfer.Waiting)
		answers := make(chan string, 1)
		out := &output{}
		done := make(chan bool, 1)
		go func() {
			accepted, ok := answerOffer(t.Context(), s, tr, answers, out, nil)
			done <- accepted && ok
		}()
		out.wait(t, "Destination directory")
		dir := t.TempDir()
		if !s.Accept(tr, dir) || !tr.Move(transfer.Receiving, transfer.Accepted) {
			t.Fatal("browser could not start the transfer")
		}
		if tc.closed {
			close(answers)
		} else {
			answers <- tc.answer
		}
		if !<-done || tr.Context().Err() != nil || tr.Destination() != dir || strings.Contains(out.String(), "cancelled") {
			t.Fatalf("answer %q, closed=%v after browser acceptance: %q", tc.answer, tc.closed, out.String())
		}
	}
}

func TestOfferAndSummaryKeepNamesOnOneLine(t *testing.T) {
	tr := transfer.New(transfer.Incoming, "Desk\r1", []string{"a\nb", "Привіт", "\x1b[2J"}, 1, transfer.Waiting)
	const items = `"a\nb", Привіт, "\x1b[2J"`
	if got := offerHeading(tr, false); got != "\n\"Desk\\r1\" wants to send: "+items+"\n" {
		t.Fatalf("heading %q", got)
	}
	if got := receivedWhat(tr.View()); got != items {
		t.Fatalf("summary %q", got)
	}
	if tr.Items[0] != "a\nb" || tr.Peer != "Desk\r1" {
		t.Fatal("display changed the original names")
	}
}
