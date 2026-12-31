package network

import (
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"
)

// freeUDPPort returns a UDP port nothing listens on, so tests do not meet
// a real Loka on this machine.
func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Skip("local sockets are blocked:", err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

// waitForPeers polls until d lists n peers or a few seconds pass.
func waitForPeers(d *Discovery, n int) []Peer {
	deadline := time.Now().Add(5 * time.Second)
	for {
		peers, _ := d.List()
		if len(peers) >= n || time.Now().After(deadline) {
			return peers
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestParseAnnouncement(t *testing.T) {
	from := &net.UDPAddr{IP: net.ParseIP("192.0.2.10"), Port: 45873}
	d := New(Announcement{ID: "self"})
	valid := `{"service":"loka","id":"a","name":"desk","port":45873}`
	d.handlePacket([]byte(valid), from)
	if p := d.peers["a"]; p.Host != "192.0.2.10" || p.Name != "desk" || p.Port != 45873 {
		t.Fatalf("valid announcement rejected: %+v", p)
	}
	for _, bad := range []string{
		`{"service":"loka","id":"self","name":"me","port":45873}`,
		`{"service":"other","id":"a","name":"x","port":45873}`,
		`{"service":"loka","id":"a","name":"x","port":0}`,
		`{"service":"loka","id":"a","name":"x","port":70000}`,
		`{"service":"loka","id":"","name":"x","port":45873}`,
		`not json`,
	} {
		d := New(Announcement{ID: "self"})
		d.handlePacket([]byte(bad), from)
		if len(d.peers) != 0 || len(d.asked) != 0 {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestListenRecordsDatagrams(t *testing.T) {
	d := New(Announcement{ID: "self", Name: "me"})
	d.port = freeUDPPort(t)
	listener, err := d.joinGroup()
	if err != nil {
		t.Skip("multicast is unavailable:", err)
	}
	ctx := t.Context()
	go d.serve(ctx, listener)

	payload, _ := json.Marshal(Announcement{Service: "loka", ID: "other", Name: "laptop", Port: 1234})
	conn, err := net.Dial("udp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(d.port)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	if peers := waitForPeers(d, 1); len(peers) != 1 || peers[0].Name != "laptop" || peers[0].Host != "127.0.0.1" || peers[0].Port != 1234 {
		t.Fatalf("got %+v", peers)
	}
}

// TestDevicesFindEachOther runs two devices on this machine over real
// multicast. Each must list the other and not itself.
func TestDevicesFindEachOther(t *testing.T) {
	port := freeUDPPort(t)
	ctx := t.Context()
	a := New(Announcement{ID: "a", Name: "alpha", Port: 1})
	b := New(Announcement{ID: "b", Name: "beta", Port: 2})
	for _, d := range []*Discovery{a, b} {
		d.port = port
		listener, err := d.joinGroup()
		if err != nil {
			t.Skip("multicast is unavailable:", err)
		}
		go d.serve(ctx, listener)
	}
	for _, d := range []*Discovery{a, b} {
		go d.Announce(ctx)
	}
	peersA, peersB := waitForPeers(a, 1), waitForPeers(b, 1)
	if len(peersA) != 1 || peersA[0].ID != "b" || len(peersB) != 1 || peersB[0].ID != "a" {
		t.Fatalf("alpha sees %+v, beta sees %+v", peersA, peersB)
	}
}

// TestSearchAsksDevicesToAnswer checks that a search hears a device long
// before its next announcement, because the device answers the query.
func TestSearchAsksDevicesToAnswer(t *testing.T) {
	port := freeUDPPort(t)
	answeringDevice(t, port, "b")
	a := New(Announcement{ID: "a"})
	a.port = port
	start := time.Now()
	a.Search(t.Context())
	took := time.Since(start)
	peers, problem := a.List()
	if len(peers) != 1 || peers[0].ID != "b" || problem != "" {
		t.Fatalf("found %+v, problem %q", peers, problem)
	}
	if took > searchFor+500*time.Millisecond {
		t.Fatalf("search took %v", took)
	}
}

func TestQueryIsNotADevice(t *testing.T) {
	from := &net.UDPAddr{IP: net.ParseIP("192.0.2.10"), Port: 45873}
	d := New(Announcement{ID: "self"})
	d.handlePacket([]byte(`{"service":"loka","query":true,"id":"self"}`), from)
	if len(d.asked) != 0 {
		t.Fatal("answered our own query")
	}
	d.handlePacket([]byte(`{"service":"loka","id":"a","name":"desk","port":45873}`), from)
	if len(d.asked) != 0 {
		t.Fatal("an announcement counted as a query")
	}
	d.handlePacket([]byte(`{"service":"loka","query":true,"id":"b"}`), from)
	if len(d.asked) != 1 {
		t.Fatal("ignored a query")
	}
	d.handlePacket([]byte(`{"service":"loka","query":true,"id":"b","port":45873}`), from)
	if _, ok := d.peers["b"]; ok {
		t.Fatal("a query counted as a device")
	}
}

// answeringDevice runs a device on port that answers queries, and waits
// out its first announcement, so anything heard soon after must be an
// answer.
func answeringDevice(t *testing.T, port int, id string) {
	t.Helper()
	d := New(Announcement{ID: id, Name: id, Port: 2})
	d.port = port
	listener, err := d.joinGroup()
	if err != nil {
		t.Skip("multicast is unavailable:", err)
	}
	go d.serve(t.Context(), listener)
	go d.Announce(t.Context())
	time.Sleep(2 * answerGap)
}

// TestStartingDeviceAsks starts a device next to one already running. The
// new device must list it at once, not at its next announcement, and say
// it's searching from the moment Start returns, before its query goes out,
// until searchFor passes.
func TestStartingDeviceAsks(t *testing.T) {
	port := freeUDPPort(t)
	answeringDevice(t, port, "b")
	a := New(Announcement{ID: "a", Name: "alpha", Port: 1})
	a.port = port
	if a.Searching() {
		t.Fatal("searching before it started")
	}
	start := time.Now()
	a.Start(t.Context())
	if !a.Searching() {
		t.Fatal("not searching right after Start, so a page opened now would say no devices")
	}
	peers := waitForPeers(a, 1)
	if took := time.Since(start); len(peers) != 1 || peers[0].ID != "b" || took > searchFor {
		t.Fatalf("found %+v after %v", peers, took)
	}
	if !a.Searching() {
		t.Fatal("not searching right after asking")
	}
	time.Sleep(searchFor)
	if a.Searching() {
		t.Fatal("still searching after searchFor")
	}
}

// TestStartFailureStopsSearching has another program hold the discovery
// port, so joining the group fails while asking still works. The device
// must show why, and never say it's looking for devices once it does.
// Every Status in between must say one or the other, or the page would
// show "No devices found" and wait three seconds.
func TestStartFailureStopsSearching(t *testing.T) {
	port := freeUDPPort(t)
	// Without SO_REUSEADDR, so Loka can't share the port.
	holder, err := net.ListenPacket("udp4", ":"+strconv.Itoa(port))
	if err != nil {
		t.Skip("could not hold the port:", err)
	}
	defer holder.Close()
	d := New(Announcement{ID: "a"})
	d.port = port
	d.Start(t.Context())
	deadline := time.Now().Add(searchFor)
	failed := false
	for time.Now().Before(deadline) {
		_, problem, searching := d.Status()
		switch {
		case problem != "" && searching:
			t.Fatalf("searching while showing %q", problem)
		case problem == "" && !searching:
			t.Fatal("neither searching nor showing a problem")
		}
		failed = failed || problem != ""
	}
	if !failed {
		t.Skip("joining the group did not fail here")
	}
	d.mu.Lock()
	asked := !d.askedAt.IsZero()
	d.mu.Unlock()
	if !asked {
		t.Fatal("never asked for devices, so the test missed the query that set searching again")
	}
}
