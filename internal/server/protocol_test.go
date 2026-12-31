package server

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/sprytnyk/loka/internal/transfer"
)

func TestPhoneProtocol(t *testing.T) {
	s, base := startServer(t)
	client := browser(s)
	request := func(path, secret, body string, want int) map[string]string {
		t.Helper()
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		r, err := http.NewRequest(method, secure(base)+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Transfer-Secret", secret)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s returned %d, want %d", path, resp.StatusCode, want)
		}
		var reply map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	request("/peer/offer", "", `{"kind":"text","size":0}`, 400)
	request("/peer/offer", "", `{"kind":"text","size":2}`, 403)
	body := fmt.Sprintf(`{"kind":"text","size":2,"token":%q}`, s.Session.ReceiveToken)
	reply := request("/peer/offer", "", body, 200)
	id, secret := reply["id"], reply["secret"]
	if id == "" || secret == "" || reply["name"] != "receiver" || len(reply) != 3 {
		t.Fatal("unexpected browser offer reply")
	}
	request("/peer/status/"+id, "wrong", "", 404)
	if request("/peer/status/"+id, secret, "", 200)["status"] != "accepted" {
		t.Fatal("text was not automatically accepted")
	}
	if request("/peer/upload/"+id, secret, "ї", 200)["status"] != "complete" {
		t.Fatal("text upload did not complete")
	}
	request("/peer/upload/"+id, secret, "ї", 409)
	if text, code := readTextOf(t, s, base, id); code != 200 || text != "ї" {
		t.Fatalf("desktop received %q with code %d", text, code)
	}
}

func TestDeclineOnlyWhileWaiting(t *testing.T) {
	s, base := startServer(t)
	for _, status := range []transfer.Status{transfer.Waiting, transfer.Accepted, transfer.Receiving} {
		tr := transfer.New(transfer.Incoming, "sender", []string{"file"}, 1, status)
		s.Session.Transfers.Add(tr)
		body := map[string]string{"id": tr.ID}
		code := api(t, s, base, "/api/decline", body, nil)
		if status == transfer.Waiting {
			if code != http.StatusOK || tr.Status() != transfer.Cancelled || tr.Context().Err() == nil {
				t.Fatal("decline did not cancel a waiting offer")
			}
			continue
		}
		if code != http.StatusConflict || tr.Status() != status || tr.Context().Err() != nil {
			t.Fatalf("decline after %s returned %d and left transfer %s", status, code, tr.Status())
		}
		if api(t, s, base, "/api/cancel", body, nil) != http.StatusOK || tr.Context().Err() == nil {
			t.Fatalf("cancel did not stop %s", status)
		}
	}
}

func TestUploadRequiresCompleteArchive(t *testing.T) {
	s := newTestServer(t, "receiver")
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	items := []string{"first", "second"}
	for _, name := range items {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	data := archive.Bytes()
	for _, tc := range []struct {
		name string
		body []byte
		want int
	}{
		{"empty body", nil, 400},
		{"one header", data[:512], 400},
		{"missing trailer", data[:1024], 400},
		{"half trailer", data[:1536], 400},
		{"valid archive missing one item", data[512:], 400},
		{"both empty files", data, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tr := transfer.New(transfer.Incoming, "sender", items, 0, transfer.Waiting)
			tr.Accept(dir)
			w := httptest.NewRecorder()
			s.peerUpload(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(tc.body)), tr)
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.want {
				t.Fatalf("HTTP %d, saved %d items", w.Code, len(files))
			}
			if tc.want == 200 {
				if tr.Status() != transfer.Complete || len(files) != 2 || files[0].Name() != "first" || files[1].Name() != "second" {
					t.Fatalf("status %s, files %v", tr.Status(), files)
				}
			} else if tr.Status() != transfer.Failed || len(files) != 0 {
				t.Fatalf("status %s, leftover files %v", tr.Status(), files)
			}
		})
	}
}
