package controller

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sprytnyk/loka/internal/transfer"
)

type progressLine struct {
	stdout io.Writer
	color  painter
	label  string
}

func (p *progressLine) show(v transfer.View) {
	label := fmt.Sprintf("%s: %d%%", v.Status, v.Progress) + speedAndTime(v)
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
func follow(t *transfer.Transfer, stdout io.Writer) transfer.View {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	p := colorFor(stdout)
	line := progressLine{stdout: stdout, color: p}
	defer line.end()
	warned, coded := false, false
	for {
		v := t.View()
		if v.NewDevice && !warned {
			warned = true
			line.end()
			fmt.Fprintf(stdout, "%s is a new device, not seen before. Make sure it's the one you meant.\n", v.Name)
		}
		if v.Code != "" && !coded {
			coded = true
			line.end()
			fmt.Fprintf(stdout, "Pairing code %s. Check that the receiver shows the same.\n", p.paint("1", v.Code))
		}
		line.show(v)
		if v.Status.Final() {
			return v
		}
		<-ticker.C
	}
}

// receiving holds the transfers accepted in the terminal until they end.
// A transfer on its own shows live progress. When several run, each prints
// a line as it starts and ends instead, so they don't overwrite each other.
type receiving struct {
	line    progressLine
	running []runningTransfer
	told    map[string]bool
}

type runningTransfer struct {
	t       *transfer.Transfer
	release func() bool // cancels stopping t on quit, once t has ended
}

// add starts following t, and stops t when ctx ends.
func (r *receiving) add(ctx context.Context, t *transfer.Transfer) {
	if len(r.running) > 0 {
		fmt.Fprintf(r.line.stdout, "Receiving: %s\n", receivedWhat(t.View()))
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
	if v.Status == transfer.Complete {
		if v.Kind == transfer.Text {
			return ""
		}
		if summary {
			what += speedAndTime(v)
		}
		return "Saved: " + what
	}
	if v.Error != "" {
		return fmt.Sprintf("Not received: %s. %s.", what, singleLine(v.Error))
	}
	return "Not received: " + what
}

func receivedWhat(v transfer.View) string {
	if v.Kind == transfer.Text {
		return "text"
	}
	names := make([]string, len(v.Items))
	for i, name := range v.Items {
		names[i] = singleLine(name)
	}
	return strings.Join(names, ", ")
}
