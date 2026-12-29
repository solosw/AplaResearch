package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The plugin's data directory is shared across workspaces. One file per
// mapping avoids overwriting unrelated changes made by other windows.
func workspaceMappings(workspace string) string {
	return fmt.Sprintf("mappings-%x", sha256.Sum256([]byte(workspace)))
}

func (s forwardSpec) mappingKey() string {
	port := s.RemotePort
	if s.Reverse {
		port = s.LocalPort
	}
	identity, _ := json.Marshal([]any{s.Target, s.SSHPort, s.Reverse, loopback, port, loopback})
	return fmt.Sprintf("%x", sha256.Sum256(identity))
}

type savedMapping struct {
	forwardSpec
	Key string `json:"key"`
}

func (p *portForwards) remember(f *portForward) {
	s := f.spec
	if p.savedDir == "" || f.remembered || f.state.Load().Status != "running" {
		return
	}
	s.ConnectionID = ""
	item := savedMapping{Key: s.mappingKey(), forwardSpec: s}
	if os.MkdirAll(p.savedDir, 0700) != nil {
		return
	}
	tmp, err := os.CreateTemp(p.savedDir, ".pending-")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(item)
	if tmp.Close() == nil && err == nil && os.Rename(tmp.Name(), filepath.Join(p.savedDir, item.Key+".json")) == nil {
		f.remembered = true
	}
}

func (p *portForwards) forget(key string) error {
	if p.savedDir == "" || len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		return errors.New("无效的映射记录")
	}
	if err := os.Remove(filepath.Join(p.savedDir, key+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法删除映射记录")
	}
	return nil
}

func (p *portForwards) saved(method string, raw json.RawMessage) (json.RawMessage, error) {
	if method == "ports.forget" {
		var req struct{ Key string }
		if json.Unmarshal(raw, &req) != nil {
			return nil, errors.New("映射记录参数无效")
		}
		if err := p.forget(req.Key); err != nil {
			return nil, err
		}
	}
	files, err := os.ReadDir(p.savedDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("无法读取映射记录")
	}
	items := []savedMapping{}
	for _, file := range files {
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.savedDir, file.Name()))
		var item savedMapping
		if err != nil || !exactObject(data, &item, "target", "sshPort", "localPort", "remotePort", "reverse", "key") || item.Target == "" || item.validate(true) != nil || item.Key != item.mappingKey() || file.Name() != item.Key+".json" {
			continue
		}
		items = append(items, item)
	}
	return json.Marshal(map[string]any{"items": items})
}
