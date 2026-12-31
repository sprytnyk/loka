package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"

	"github.com/sprytnyk/loka/internal/trust"
)

type deviceFile struct {
	mu   sync.Mutex
	path string
	lock string
}

func (f *deviceFile) Devices() ([]trust.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.read()
}

func (f *deviceFile) Update(change func([]trust.Device) ([]trust.Device, error)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	lock, err := openLockedFile(f.lock)
	if err != nil {
		return fmt.Errorf("could not lock the remembered devices: %w", err)
	}
	defer lock.Close()
	devices, err := f.read()
	if err != nil {
		return err
	}
	updated, err := change(slices.Clone(devices))
	if err != nil {
		return err
	}
	if slices.Equal(devices, updated) {
		return nil
	}
	return f.write(updated)
}

func (f *deviceFile) read() ([]trust.Device, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the remembered devices: %w", err)
	}
	var devices []trust.Device
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, fmt.Errorf("could not read the remembered devices in %s: %w", f.path, err)
	}
	return devices, nil
}

func (f *deviceFile) write(devices []trust.Device) error {
	data, err := json.MarshalIndent(devices, "", "  ")
	if err != nil {
		return err
	}
	if err := writePrivateFile(f.path, ".devices-*", append(data, '\n'), os.Rename); err != nil {
		return fmt.Errorf("could not save the remembered devices: %w", err)
	}
	return nil
}
