package transfer

// NewText makes a transfer of text that starts at status.
func NewText(direction Direction, peer, text string, status Status) *Transfer {
	t := New(direction, peer, nil, int64(len(text)), status)
	t.Kind, t.text = Text, text
	return t
}

// NewTextLink makes a link that shows text.
func NewTextLink(text string) *Transfer {
	t := NewText(Outgoing, "Link", text, Shared)
	t.Token = RandomToken(24)
	return t
}

// Text returns the text to send or serve, or the text received and not
// yet read.
func (t *Transfer) Text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.text
}

// ReceiveText keeps the text until it is read and reports whether it
// completed the transfer before cancellation.
func (t *Transfer) ReceiveText(text string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status != Receiving {
		return false
	}
	if t.ctx.Err() != nil {
		t.status = Cancelled
		return false
	}
	t.text, t.unread, t.status = text, true, Complete
	return true
}

// Unread reports whether received text waits to be read.
func (t *Transfer) Unread() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.unread
}

// Dismiss drops received text once it was read.
func (t *Transfer) Dismiss() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text, t.unread = "", false
}

// dropSentText drops text this device no longer needs to send or serve,
// once the transfer has ended. Callers hold the lock.
func (t *Transfer) dropSentText() {
	if t.Direction == Outgoing && t.status.Final() {
		t.text = ""
	}
}
