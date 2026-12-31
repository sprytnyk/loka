package trust

import (
	"fmt"
	"slices"
)

// Device is another Loka this device remembers.
type Device struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"` // SHA-256 of its certificate
	// Where it last took a transfer from this device, to send there
	// again without searching the network.
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
}

// Standing is what this device knows of another.
type Standing int

const (
	New     Standing = iota // never remembered
	Known                   // remembered with this certificate
	Changed                 // remembered with another certificate
)

type DeviceRepository interface {
	Devices() ([]Device, error)
	Update(func([]Device) ([]Device, error)) error
}

// Devices returns the remembered devices.
func (s *Store) Devices() ([]Device, error) {
	return s.devices.Devices()
}

// Check says whether the device with this ID is new, known with this
// certificate, or known with another one. When it is not new, it also
// returns the device as remembered.
func (s *Store) Check(id, fingerprint string) (Standing, Device, error) {
	devices, err := s.Devices()
	if err != nil {
		return New, Device{}, err
	}
	i := slices.IndexFunc(devices, func(d Device) bool { return d.ID == id })
	switch {
	case i < 0:
		return New, Device{}, nil
	case devices[i].Fingerprint == fingerprint:
		return Known, devices[i], nil
	default:
		return Changed, devices[i], nil
	}
}

// Remember saves a device, or its new name or address. A device with no
// address keeps the one remembered. It never replaces a device's
// certificate: that takes Forget first.
func (s *Store) Remember(d Device) error {
	return s.devices.Update(func(devices []Device) ([]Device, error) {
		for i, old := range devices {
			if old.ID != d.ID {
				continue
			}
			if old.Fingerprint != d.Fingerprint {
				return nil, fmt.Errorf("%s is remembered with another certificate", old.Name)
			}
			if d.Host == "" {
				d.Host, d.Port = old.Host, old.Port
			}
			devices[i] = d
			return devices, nil
		}
		return append(devices, d), nil
	})
}

// Forget drops the devices that match and returns them.
func (s *Store) Forget(match func(Device) bool) ([]Device, error) {
	return s.ForgetChosen(func(devices []Device) ([]Device, error) {
		return slices.DeleteFunc(devices, func(d Device) bool { return !match(d) }), nil
	})
}

// ForgetChosen passes all the remembered devices to choose, then drops
// the ones it returns and returns them. It holds the lock from reading the
// list until saving it, so no other change lands in between. An error from
// choose forgets nothing.
func (s *Store) ForgetChosen(choose func([]Device) ([]Device, error)) ([]Device, error) {
	var forgotten []Device
	err := s.devices.Update(func(devices []Device) ([]Device, error) {
		chosen, err := choose(slices.Clone(devices))
		if err != nil || len(chosen) == 0 {
			return devices, err
		}
		ids := make(map[string]bool, len(chosen))
		for _, d := range chosen {
			ids[d.ID] = true
		}
		kept := slices.DeleteFunc(devices, func(d Device) bool {
			if !ids[d.ID] {
				return false
			}
			forgotten = append(forgotten, d)
			return true
		})
		return kept, nil
	})
	return forgotten, err
}

// ChangedError is a remembered device showing a different certificate.
// A reinstalled Loka gets a new ID too, and shows as a new device, so this
// means another device is using the remembered one's ID. IDs are announced
// to the whole network, so anyone can do that. The error therefore never
// suggests forgetting the device.
type ChangedError struct {
	Device Device
}

func (e *ChangedError) Error() string {
	return fmt.Sprintf("%s showed a different certificate than before, so another device is probably posing as it. Loka refused it", e.Device.Name)
}
