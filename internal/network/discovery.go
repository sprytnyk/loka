// Package network finds Loka devices on the local network over multicast
// and lists this device's addresses.
package network

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultPort   = 45873
	discoveryAddr = "239.255.45.87"
	AnnounceEvery = 3 * time.Second
	peerTimeout   = 12 * time.Second

	// Loka sends each query again after askAgain, in case the first was
	// lost. Answers arrive within searchFor, which is how long a search
	// lasts. A device answers at most once per answerGap, however often
	// it's asked.
	askAgain  = 300 * time.Millisecond
	searchFor = time.Second
	answerGap = 200 * time.Millisecond
)

// Announcement is what each device multicasts every few seconds. With
// Query set, it asks every device to announce itself now instead.
type Announcement struct {
	Service string `json:"service"`
	Query   bool   `json:"query,omitempty"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Port    int    `json:"port"`
}

// Peer is a device found on the local network.
type Peer struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Host string    `json:"host"`
	Port int       `json:"port"`
	seen time.Time // when it last announced itself
}

// Discovery finds devices on the local network. The listener writes peers
// and the announcer writes announceErr. Both use the discovery's lock.
type Discovery struct {
	self Announcement
	port int // the UDP port to listen and announce on

	asked chan struct{} // the listener heard a query

	mu          sync.Mutex
	peers       map[string]Peer
	listenErr   string
	announceErr string
	askedAt     time.Time // when this device last asked for devices
	starting    bool      // Start began, and its first query is yet to go out
}

// New makes a Discovery that announces self.
func New(self Announcement) *Discovery {
	self.Service = "loka"
	return &Discovery{self: self, port: DefaultPort, asked: make(chan struct{}, 1), peers: map[string]Peer{}}
}

// List returns the devices heard from recently, by name, and any problem
// that may hide devices.
func (d *Discovery) List() ([]Peer, string) {
	peers, problem, _ := d.Status()
	return peers, problem
}

// Status returns what List and Searching return, read under one lock.
// Read one after the other, a problem that starts between the two reads
// would show as neither a problem nor a search.
func (d *Discovery) Status() (peers []Peer, problem string, searching bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.list(), cmp.Or(d.listenErr, d.announceErr), d.searching()
}

func (d *Discovery) list() []Peer {
	var peers []Peer
	for _, p := range d.peers {
		if time.Since(p.seen) < peerTimeout {
			peers = append(peers, p)
		}
	}
	slices.SortFunc(peers, func(a, b Peer) int {
		return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID)
	})
	return peers
}

// Start listens for other devices and announces this one until ctx is
// done. It joins the multicast group before asking for devices, so it
// hears the answers. Searching is true from when Start returns, so a page
// that asks before the query goes out still waits for the answers.
func (d *Discovery) Start(ctx context.Context) {
	d.mu.Lock()
	d.starting = true
	d.mu.Unlock()
	go func() {
		if conn, err := d.joinGroup(); err != nil {
			d.listenFailed(err)
		} else {
			go d.serve(ctx, conn)
		}
		d.Announce(ctx)
	}()
}

func (d *Discovery) listenFailed(err error) {
	d.mu.Lock()
	d.listenErr = fmt.Sprintf("Discovery could not start: %v. Check your firewall and network connection.", err)
	d.mu.Unlock()
}

// serve reads announcements from conn until ctx is done.
func (d *Discovery) serve(ctx context.Context, conn net.PacketConn) {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	defer conn.Close()
	buf := make([]byte, 4096)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if isQuery(buf[:n], d.self.ID) {
			select {
			case d.asked <- struct{}{}:
			default:
			}
			continue
		}
		host, _, _ := net.SplitHostPort(from.String())
		if p, ok := parseAnnouncement(buf[:n], host, d.self.ID); ok {
			d.mu.Lock()
			d.peers[p.ID] = p
			d.mu.Unlock()
		}
	}
}

// joinGroup listens on the discovery port and joins the multicast group on
// every interface that will let it.
func (d *Discovery) joinGroup() (net.PacketConn, error) {
	config := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		return control(c, reuseAddr)
	}}
	conn, err := config.ListenPacket(context.Background(), "udp4", fmt.Sprintf(":%d", d.port))
	if err != nil {
		return nil, err
	}
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		conn.Close()
		return nil, err
	}
	group := ipv4(net.ParseIP(discoveryAddr))
	var joinErr error
	joined := false
	for _, addr := range multicastAddresses() {
		err := control(raw, func(fd uintptr) error { return joinGroup(fd, group, addr) })
		if err == nil {
			joined = true
		}
		joinErr = cmp.Or(joinErr, err)
	}
	if !joined {
		conn.Close()
		return nil, fmt.Errorf("could not join on any network interface: %w", joinErr)
	}
	return conn, nil
}

// Announce tells other devices about this one until ctx is done, every
// few seconds and whenever one asks. It first asks the devices already
// running to announce themselves, so this device lists them at once.
func (d *Discovery) Announce(ctx context.Context) {
	payload, _ := json.Marshal(d.self)
	m, err := newMulticaster(d.port)
	if err != nil {
		d.setAnnounceErr(fmt.Sprintf("Could not start device announcements: %v", err))
		return
	}
	defer m.conn.Close()
	ticker := time.NewTicker(AnnounceEvery)
	defer ticker.Stop()
	var last time.Time
	announce := func() {
		if m.send(payload) {
			d.setAnnounceErr("")
		} else {
			d.setAnnounceErr("Could not announce this device. Check your firewall and network connection.")
		}
		last = time.Now()
	}
	announce()
	defer d.ask(m).Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			announce()
		case <-d.asked:
			if time.Since(last) >= answerGap {
				announce()
			}
		}
	}
}

// Search asks every device to announce itself at once, and listens for
// searchFor.
func (d *Discovery) Search(ctx context.Context) {
	conn, err := d.joinGroup()
	if err != nil {
		d.listenFailed(err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, searchFor)
	defer cancel()
	served := make(chan struct{})
	go func() {
		d.serve(ctx, conn)
		close(served)
	}()
	defer func() {
		cancel()
		<-served
	}()

	m, err := newMulticaster(d.port)
	if err != nil {
		d.setAnnounceErr(fmt.Sprintf("Could not ask for devices: %v", err))
		return
	}
	defer m.conn.Close()
	defer d.ask(m).Stop()
	<-ctx.Done()
}

// ask sends a query now and again after askAgain, and returns the timer
// of the second one.
func (d *Discovery) ask(m *multicaster) *time.Timer {
	query, _ := json.Marshal(Announcement{Service: "loka", Query: true, ID: d.self.ID})
	if !m.send(query) {
		d.setAnnounceErr("Could not ask for devices. Check your firewall and network connection.")
	}
	d.mu.Lock()
	d.askedAt = time.Now()
	d.starting = false
	d.mu.Unlock()
	return time.AfterFunc(askAgain, func() { m.send(query) })
}

// Searching says whether this device is about to ask for devices, or
// asked within searchFor, so their answers may still be coming. It is
// false while List reports a problem.
func (d *Discovery) Searching() bool {
	_, _, searching := d.Status()
	return searching
}

func (d *Discovery) searching() bool {
	return d.listenErr == "" && d.announceErr == "" && (d.starting || time.Since(d.askedAt) < searchFor)
}

// multicaster sends datagrams to the discovery group on every interface.
type multicaster struct {
	conn  net.PacketConn
	raw   syscall.RawConn
	group *net.UDPAddr
}

func newMulticaster(port int) (*multicaster, error) {
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return nil, err
	}
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &multicaster{conn: conn, raw: raw, group: &net.UDPAddr{IP: net.ParseIP(discoveryAddr), Port: port}}, nil
}

// send says whether payload went out on any interface.
func (m *multicaster) send(payload []byte) bool {
	sent := false
	for _, addr := range multicastAddresses() {
		err := control(m.raw, func(fd uintptr) error { return multicastInterface(fd, addr) })
		if err != nil {
			continue
		}
		if _, err := m.conn.WriteTo(payload, m.group); err == nil {
			sent = true
		}
	}
	return sent
}

func (d *Discovery) setAnnounceErr(text string) {
	d.mu.Lock()
	d.announceErr = text
	d.mu.Unlock()
}

// isQuery says whether a datagram is another device asking every device
// to announce itself.
func isQuery(data []byte, selfID string) bool {
	var a Announcement
	return json.Unmarshal(data, &a) == nil && a.Service == "loka" && a.Query && a.ID != selfID
}

// parseAnnouncement checks a datagram and turns it into a peer. It ignores
// this device's own announcements.
func parseAnnouncement(data []byte, host, selfID string) (Peer, bool) {
	var a Announcement
	if json.Unmarshal(data, &a) != nil || a.Service != "loka" || a.ID == "" || a.ID == selfID ||
		a.Port <= 0 || a.Port > 65535 || host == "" {
		return Peer{}, false
	}
	return Peer{ID: a.ID, Name: truncate(a.Name, 255), Host: host, Port: a.Port, seen: time.Now()}, true
}

// multicastAddresses lists the interface addresses to join and announce on,
// or the "any" address when there are none.
func multicastAddresses() [][4]byte {
	found, _ := interfaceAddresses()
	var addrs [][4]byte
	for _, a := range found {
		if ip := net.ParseIP(a.ip); ip != nil && !ip.IsLoopback() {
			addrs = append(addrs, ipv4(ip))
		}
	}
	if len(addrs) == 0 {
		addrs = append(addrs, [4]byte{})
	}
	return addrs
}

func ipv4(ip net.IP) [4]byte {
	return [4]byte(ip.To4())
}

// control runs a socket option call on the raw socket.
func control(c syscall.RawConn, f func(fd uintptr) error) error {
	var opErr error
	if err := c.Control(func(fd uintptr) { opErr = f(fd) }); err != nil {
		return err
	}
	return opErr
}

// truncate shortens s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
