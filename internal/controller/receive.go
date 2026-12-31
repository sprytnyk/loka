package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
)

// receiveLoop asks about one offer at a time while the transfers already
// accepted keep going. Only this loop writes to stdout. Live progress waits
// while a prompt is open, and other news shows above the prompt. It returns
// when ctx ends or the server stops.
func receiveLoop(ctx context.Context, s *service.Session, stdin io.Reader, stdout io.Writer, served <-chan error) error {
	p := colorFor(stdout)
	running := receiving{
		line: progressLine{stdout: stdout, color: p},
		told: make(map[string]bool),
	}
	defer running.line.end()
	answers := readAnswers(ctx, stdin)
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
		if b := running.news(s, true); len(b) > 0 {
			running.line.end()
			stdout.Write(b)
		}
		t := firstWaiting(s)
		if t == nil {
			continue
		}
		running.line.end()        // no live progress until the person answers
		running.told[t.ID] = true // answerOffer says how it ends
		skipStaleAnswer(stdin, answers)
		heading := offerHeading(t, p)
		io.WriteString(stdout, heading)
		// News above the prompt pushes the offer up, so it shows again.
		newsAbove := func() []byte {
			if b := running.news(s, false); len(b) > 0 {
				return append(b, heading...)
			}
			return nil
		}
		accepted, ok := answerOffer(ctx, s, t, answers, stdout, newsAbove)
		if !ok {
			return <-served
		}
		if accepted {
			running.add(ctx, t)
		}
	}
}

func (r *receiving) news(s *service.Session, live bool) []byte {
	var b bytes.Buffer
	r.update(&b, live)
	for _, t := range s.Transfers.All() {
		if t.Direction != transfer.Incoming {
			continue
		}
		if t.Kind == transfer.Text {
			if text := t.Text(); text != "" {
				heading := sender(t) + " sent text:"
				fmt.Fprintf(&b, "\n%s\n%s\n", r.line.color.paint("1", heading), escapeTerminalControls(text))
				t.Dismiss()
				continue
			}
		}
		// Offers from Lokas that failed before the person saw them: a
		// refused device, or a pairing that didn't finish.
		if t.DeviceID == "" || t.Destination() != "" || r.told[t.ID] {
			continue
		}
		if v := t.View(); v.Status == transfer.Failed {
			r.told[t.ID] = true
			fmt.Fprintf(&b, "\nRefused a transfer from %s: %s\n", displayPeerName(v.Name), singleLine(v.Error))
		}
	}
	if w := s.Warning(); w != "" && !r.told[w] {
		r.told[w] = true
		fmt.Fprintf(&b, "\n%s\n", singleLine(w))
	}
	return b.Bytes()
}

func offerHeading(t *transfer.Transfer, p painter) string {
	v := t.View()
	var heading string
	if t.Kind == transfer.Text {
		heading = fmt.Sprintf("\n%s wants to send text.\n", sender(t))
	} else {
		heading = fmt.Sprintf("\n%s wants to send: %s\n", sender(t), receivedWhat(v))
		if v.AtItemLimit {
			heading += fmt.Sprintf("Only the first %d names are shown. There may be more items.\n", len(t.Items))
		}
	}
	if v.Code != "" {
		heading += fmt.Sprintf("Pairing code %s. Check that the sender shows the same.\n", p.paint("1", v.Code))
	}
	return heading
}

// sender names who offers t, and warns when it comes from a device Loka
// hasn't seen before.
func sender(t *transfer.Transfer) string {
	name := displayPeerName(t.Peer)
	switch {
	case t.Browser:
		return "A browser at " + name
	case t.NewDevice():
		return name + " (new device, not seen before)"
	}
	return name
}

func firstWaiting(s *service.Session) *transfer.Transfer {
	for _, t := range s.Transfers.All() {
		if t.Direction == transfer.Incoming && t.Status() == transfer.Waiting {
			return t
		}
	}
	return nil
}
