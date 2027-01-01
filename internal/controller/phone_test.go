package controller

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sprytnyk/loka/internal/treetest"
)

func TestPhoneTextAppearsInTerminal(t *testing.T) {
	app := testCLI(t)
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")
	received, stop, code := app.runLoka(t, strings.NewReader(""), "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	base := "https://127.0.0.1:" + port
	client := app.browser(t)
	const text = "text from a phone"
	body := `{"kind":"text","size":` + strconv.Itoa(len(text)) + `,"token":"` + receiveToken(t, port) + `"}`
	resp, err := client.Post(base+"/peer/offer", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var offer struct{ ID, Secret string }
	err = json.NewDecoder(resp.Body).Decode(&offer)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || offer.ID == "" || offer.Secret == "" {
		t.Fatalf("could not offer phone text: HTTP %d, %v", resp.StatusCode, err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/peer/upload/"+offer.ID, strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Transfer-Secret", offer.Secret)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("could not upload phone text: HTTP %d", resp.StatusCode)
	}
	received.wait(t, regexp.QuoteMeta("\n\x1b[1mA browser at 127.0.0.1 sent text:\x1b[0m\n"+text+"\n"))
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("receive exited %d, output %q", c, received.String())
	}
}

// TestReceiveStopsAfterAccepting stops loka receive after it accepted an
// offer whose sender never starts uploading.
func TestReceiveStopsAfterAccepting(t *testing.T) {
	t.Parallel()
	app := testCLI(t)
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := app.runLoka(t, stdin, "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	token := receiveToken(t, port)
	offer := strings.NewReader(`{"name":"stalled","items":["x"],"size":1,"token":"` + token + `"}`)
	resp, err := app.browser(t).Post("https://127.0.0.1:"+port+"/peer/offer", "application/json", offer)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	received.wait(t, `wants to send: x\nDestination directory`)
	io.WriteString(answer, t.TempDir()+"\n")
	received.wait(t, `accepted: 0%`)

	stopReceiving()
	select {
	case c := <-receiveCode:
		if c != 0 {
			t.Fatalf("receive exited %d, output %q", c, received.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("receive kept running after it was stopped, output %q", received.String())
	}
}

func TestReceiveStreamsPhoneUpload(t *testing.T) {
	t.Parallel()
	app := testCLI(t)
	destination := t.TempDir()
	received, stop, code := app.runLoka(t, strings.NewReader(destination+"\n"), "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	base := "https://127.0.0.1:" + port
	client := app.browser(t)
	t.Cleanup(client.CloseIdleConnections)
	// An older browser tab can still send its old offer and use streaming.
	offer := `{"items":["file.bin"],"size":2048,"resume":true,"token":"` + receiveToken(t, port) + `"}`
	resp, err := client.Post(base+"/peer/offer", "application/json", strings.NewReader(offer))
	if err != nil {
		t.Fatal(err)
	}
	var offered struct {
		ID, Secret string
		ChunkBytes *int `json:"chunk_bytes"`
	}
	err = json.NewDecoder(resp.Body).Decode(&offered)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || offered.ID == "" || offered.Secret == "" || offered.ChunkBytes != nil {
		t.Fatalf("expected a streaming offer reply: HTTP %d, %v", resp.StatusCode, err)
	}
	received.wait(t, `accepted: 0%`)

	payload := bytes.Repeat([]byte("x"), 2048)
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	if err := w.WriteHeader(&tar.Header{Name: "file.bin", Size: int64(len(payload)), Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/peer/upload/"+offered.ID, &archive)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Transfer-Secret", offered.Secret)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: HTTP %d", resp.StatusCode)
	}
	received.wait(t, `complete: 100%`)
	got, err := os.ReadFile(filepath.Join(destination, "file.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("saved file: %d bytes, %v", len(got), err)
	}
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("receive exited %d", c)
	}
}

// TestReceiveTakesOfferDuringUpload keeps a phone upload half done while
// loka send offers a directory. The receiver asks about it and saves it
// before the upload ends, then saves the upload too.
func TestReceiveTakesOfferDuringUpload(t *testing.T) {
	t.Parallel()
	app := testCLI(t)
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stop, code := app.runLoka(t, stdin, "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	base := "https://127.0.0.1:" + port
	client := app.browser(t)
	t.Cleanup(client.CloseIdleConnections)
	phoneDestination, sendDestination := t.TempDir(), t.TempDir()

	payload := bytes.Repeat([]byte("x"), 1<<20)
	offer := `{"items":["file.bin"],"size":` + strconv.Itoa(len(payload)) + `,"resume":true,"token":"` + receiveToken(t, port) + `"}`
	resp, err := client.Post(base+"/peer/offer", "application/json", strings.NewReader(offer))
	if err != nil {
		t.Fatal(err)
	}
	var offered struct{ ID, Secret string }
	err = json.NewDecoder(resp.Body).Decode(&offered)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	received.wait(t, `wants to send: file.bin\nDestination directory`)
	io.WriteString(answer, phoneDestination+"\n")
	received.wait(t, `accepted: 0%`)

	body, upload := io.Pipe()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/peer/upload/"+offered.ID, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Transfer-Secret", offered.Secret)
	uploaded := make(chan int, 1)
	go func() {
		resp, err := client.Do(req)
		if err != nil {
			uploaded <- 0
			return
		}
		resp.Body.Close()
		uploaded <- resp.StatusCode
	}()
	archive := tar.NewWriter(upload)
	if err := archive.WriteHeader(&tar.Header{Name: "file.bin", Size: int64(len(payload)), Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	half := len(payload) / 2
	if _, err := archive.Write(payload[:half]); err != nil {
		t.Fatal(err)
	}
	received.wait(t, `receiving: [1-9]\d?%`)

	source := t.TempDir()
	treetest.Write(t, source, map[string]string{"dir/a.txt": "a"})
	sent, _, sendCode := app.runLoka(t, nil, "send", filepath.Join(source, "dir"), "--to", "127.0.0.1", "--peer-port", port)
	received.wait(t, `wants to send: dir\nPairing code \d{3} \d{3}\. Check that the sender shows the same\.\nDestination directory`)
	io.WriteString(answer, sendDestination+"\n")
	if c := <-sendCode; c != 0 {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	received.wait(t, `Receiving: dir\n(?:.*\n)*Saved: dir at [\d.]+ Mbps in \d+s\n`)
	treetest.Same(t, treetest.Read(t, sendDestination), treetest.Read(t, source))

	if _, err := archive.Write(payload[half:]); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	upload.Close()
	if status := <-uploaded; status != http.StatusOK {
		t.Fatalf("upload: HTTP %d, output %q", status, received.String())
	}
	received.wait(t, `\rcomplete: 100% at [\d.]+ Mbps in \d+s\nSaved: file\.bin\n`) // file.bin ran alone, so its progress line showed the speed
	if got, err := os.ReadFile(filepath.Join(phoneDestination, "file.bin")); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("saved file: %d bytes, %v", len(got), err)
	}
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("receive exited %d", c)
	}
}
