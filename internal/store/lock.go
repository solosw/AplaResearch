package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/solosw/AplaResearch/sdk/workerlock"
)

// Keep lock files in Config so all cores serialize read-modify-write operations
// and coordinate plugin directory changes with their persisted enabled state.
func (s *Store) lock(name string, exclusive, try bool) (*os.File, error) {
	path := filepath.Join(s.Root, "Config", name)
	if _, err := regular(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := workerlock.LockFile(f, exclusive, try); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Always take the registry lock first. Only the per-plugin shared lock lives
// past authorization. Writers never wait for long-lived streams to finish.
func (s *Store) registry(write bool) (*os.File, map[string]bool, error) {
	for _, d := range []string{"", "Config"} {
		if err := directory(filepath.Join(s.Root, d), false); err != nil {
			return nil, nil, err
		}
	}
	f, err := s.lock(".plugins.lock", write, false)
	if err != nil {
		return nil, nil, err
	}
	enabled, err := s.readEnabled()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, enabled, nil
}

var ErrRunning = workerlock.ErrRunning

// Acquire returns an authorized installation and a release function to call
// after its process exits. Disabling it meanwhile prevents further starts.
func (s *Store) Acquire(id string) (Plugin, func(), error) {
	if !externalID(id) {
		return Plugin{}, nil, fmt.Errorf("invalid plugin ID: %q", id)
	}
	registry, enabled, err := s.registry(false)
	if err != nil {
		return Plugin{}, nil, err
	}
	defer registry.Close()
	if !enabled[id] {
		return Plugin{}, nil, errors.New("请先启用插件")
	}
	for _, d := range []string{"Plugins", "Data", "Logs"} {
		if err := directory(filepath.Join(s.Root, d), false); err != nil {
			return Plugin{}, nil, err
		}
	}
	p, err := s.plugin(id, launchPlugin)
	if err != nil {
		return Plugin{}, nil, err
	}
	if p.ID == "" {
		return Plugin{}, nil, fmt.Errorf("未找到插件 %s", id)
	}
	order, err := resolveDependencies(filepath.Join(s.Root, "Plugins"), p, launchPlugin, enabled)
	if err != nil {
		return Plugin{}, nil, err
	}
	// Keep every installation used by the process pinned across cores.
	var pins []*os.File
	release := func() {
		for _, pin := range pins {
			pin.Close()
		}
	}
	for _, dep := range order {
		pin, err := s.lock(".run-"+dep, false, true)
		if err != nil {
			release()
			return Plugin{}, nil, err
		}
		pins = append(pins, pin)
	}
	p.Enabled = true
	return p, release, nil
}
