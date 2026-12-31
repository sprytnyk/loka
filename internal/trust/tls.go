package trust

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/netip"
)

// Identify returns the ID and fingerprint a peer's certificate shows.
func Identify(cert *x509.Certificate) (id, fingerprint string) {
	sum := sha256.Sum256(cert.Raw)
	return cert.Subject.CommonName, hex.EncodeToString(sum[:])
}

// Fingerprint is this device's certificate fingerprint, as other Lokas
// see it.
func (s *Store) Fingerprint() string {
	_, fp := Identify(s.cert.Leaf)
	return fp
}

// PeerName is the server name a Loka asks for when it connects to
// another. It tells Lokas from browsers before any certificate is sent:
// browsers send no name when they connect to an address.
const PeerName = "peer.loka.invalid"

// ServerConfig is for this device's port. Other Lokas get this device's
// certificate and must show theirs, which the handlers check. Browsers
// get a certificate from this device's authority.
func (s *Store) ServerConfig() *tls.Config {
	peers := &tls.Config{
		Certificates: []tls.Certificate{s.cert},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS13,
	}
	browsers := &tls.Config{
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			addr, err := netip.ParseAddrPort(hello.Conn.LocalAddr().String())
			if err != nil {
				return nil, err
			}
			return s.BrowserCertificate(addr.Addr())
		},
		MinVersion: tls.VersionTLS12,
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if hello.ServerName == PeerName {
				return peers, nil
			}
			return browsers, nil
		},
	}
}

// ClientConfig is for connecting to another device. check sees the other
// device's ID and fingerprint and can refuse it. The usual certificate
// checks are off because certificates here are self-signed; check pins
// them instead. The handshake still proves the other device holds its
// certificate's key.
func (s *Store) ClientConfig(check func(id, fingerprint string) error) *tls.Config {
	return &tls.Config{
		Certificates:       []tls.Certificate{s.cert},
		ServerName:         PeerName,
		InsecureSkipVerify: true,
		MinVersion:         tls.VersionTLS13,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the other device sent no certificate")
			}
			return check(Identify(cs.PeerCertificates[0]))
		},
	}
}
