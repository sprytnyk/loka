package server

import (
	"encoding/json"
	"fmt"
	"net/http"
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
