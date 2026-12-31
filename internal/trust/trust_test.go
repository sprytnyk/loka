package trust

import (
	"crypto/tls"
	"errors"
	"net"
	"testing"
)

// TestHandshakeShowsBothDevices connects a client and a server and checks
// each sees the other's ID, and that the client can refuse the server.
func TestHandshakeShowsBothDevices(t *testing.T) {
	server, client := testIdentity(t, authority()), testIdentity(t, authority())
	// Over TCP, not net.Pipe: the server writes session tickets after the
	// handshake, which an unbuffered pipe would block on.
	handshake := func(check func(id, fp string) error) (seenByServer string, err error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		done := make(chan string, 1)
		go func() {
			raw, err := ln.Accept()
			if err != nil {
				done <- ""
				return
			}
			defer raw.Close()
			conn := tls.Server(raw, server.ServerConfig())
			if conn.Handshake() != nil {
				done <- ""
				return
			}
			id, _ := Identify(conn.ConnectionState().PeerCertificates[0])
			done <- id
		}()
		raw, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		conn := tls.Client(raw, client.ClientConfig(check))
		err = conn.Handshake()
		if err == nil {
			conn.Read(make([]byte, 1)) // a TLS 1.3 server checks the client's certificate here
		}
		raw.Close()
		return <-done, err
	}
	var seenByClient string
	seen, err := handshake(func(id, _ string) error { seenByClient = id; return nil })
	if err != nil || seen != client.ID || seenByClient != server.ID {
		t.Fatalf("server saw %q, client saw %q, err %v", seen, seenByClient, err)
	}
	refusal := &ChangedError{Device{ID: server.ID, Name: "server"}}
	if _, err := handshake(func(string, string) error { return refusal }); !errors.Is(err, refusal) {
		t.Fatalf("got %v, want the refusal", err)
	}
}
