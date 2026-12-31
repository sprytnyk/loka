package peer

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

// Upload streams to the receiver what write writes.
func Upload(ctx context.Context, client *http.Client, url, secret string, write func(context.Context, io.Writer) error) error {
	pr, pw := io.Pipe()
	defer pr.Close()
	writeResult := make(chan error, 1)
	go func() {
		err := write(ctx, pw)
		writeResult <- err
		pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, pr)
	if err != nil {
		return err
	}
	req.Header.Set("X-Transfer-Secret", secret)
	resp, err := client.Do(req)
	if err != nil {
		pr.CloseWithError(err)
		if writeErr := <-writeResult; writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) {
			return writeErr // a local problem explains the failure better
		}
		// The receiver was reached for the offer, so a broken connection
		// now means it dropped, unless it can't be reached again.
		if transfer.Interrupted(err) && ctx.Err() == nil {
			return transfer.ErrInterrupted
		}
		return connectionError(ctx, err)
	}
	defer resp.Body.Close()
	if err := ReplyError(resp); err != nil {
		return err
	}
	return <-writeResult
}

// Call makes a small JSON request to another device.
func Call(ctx context.Context, client *http.Client, method, url, secret string, body, reply any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("X-Transfer-Secret", secret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return connectionError(ctx, err)
	}
	defer resp.Body.Close()
	if err := ReplyError(resp); err != nil {
		return err
	}
	if reply == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(reply)
}

// ReplyError turns an error reply from another device into an error.
func ReplyError(resp *http.Response) error {
	if resp.StatusCode < 400 {
		return nil
	}
	var reply struct {
		Error string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&reply)
	if reply.Error == "" {
		return &statusError{resp.StatusCode, fmt.Sprintf("The other device answered %s", resp.Status)}
	}
	return &statusError{resp.StatusCode, reply.Error}
}

// statusError is an error reply from another device, with its status.
type statusError struct {
	code int
	text string
}

func (e *statusError) Error() string { return e.text }

// connectionError explains a failed request without the request details.
func connectionError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if changed, ok := errors.AsType[*trust.ChangedError](err); ok {
		return changed
	}
	if errors.Is(err, ErrNotPicked) {
		return ErrNotPicked
	}
	if errors.Is(err, errNoLongerRemembered) {
		return errNoLongerRemembered
	}
	// An answer that isn't TLS, so not Loka. Go's client
	// reports a plain HTTP answer only in words.
	_, notTLS := errors.AsType[tls.RecordHeaderError](err)
	if notTLS || strings.Contains(err.Error(), "server gave HTTP response to HTTPS client") {
		return errors.New("Could not connect securely to the other device. Check that it runs Loka")
	}
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	return fmt.Errorf("Could not reach the other device: %w", err)
}
