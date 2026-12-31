// Package trust holds this device's certificate and the devices it has
// sent to or received from before. Lokas talk to each other over TLS with
// these certificates. A device is trusted the first time, then remembered
// by its certificate, and refused if that certificate ever changes.
//
// Browsers can't pin a certificate, so this device also has its own
// certificate authority, which a phone can install once. It vouches for
// this device's local addresses only.
package trust

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"net/netip"
	"sync"
)

// Store is this device's identity and the devices it remembers. The list
// of devices is read from disk on every check, so a device forgotten by
// another Loka process, such as loka forget, takes effect at once.
type Store struct {
	ID   string // this device, also its certificate's common name
	cert tls.Certificate
	ca   tls.Certificate // signs the certificates browsers see

	leafKey *ecdsa.PrivateKey // for every certificate browsers see in this run
	leafMu  sync.Mutex
	leaves  map[netip.Addr]*tls.Certificate // by the local address it names

	devices DeviceRepository
	caPath  string
}

func NewStore(cert, ca tls.Certificate, caPath string, devices DeviceRepository) (*Store, error) {
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Store{
		ID:      cert.Leaf.Subject.CommonName,
		cert:    cert,
		ca:      ca,
		leafKey: leafKey,
		leaves:  map[netip.Addr]*tls.Certificate{},
		devices: devices,
		caPath:  caPath,
	}, nil
}
