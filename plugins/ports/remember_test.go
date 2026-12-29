package main

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestMappingLifecycle(t *testing.T) {
	service := loopbackListener(t)
	port := service.Addr().(*net.TCPAddr).Port
	p := newPortForwards()
	defer p.Close()
	p.savedDir = filepath.Join(t.TempDir(), workspaceMappings("one"))
	s := forwardSpec{Target: "alice@lab", ConnectionID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", SSHPort: 22, RemotePort: port}
	grant, _ := testGrant(t, s, false)
	params := struct {
		forwardSpec
		Channel channelGrant
	}{s, grant}
	f := callForward(t, p, "start", params)[0]
	waitForward(t, p, f.ID, "running", "")
	if again := callForward(t, p, "start", params); len(again) != 1 || again[0].ID != f.ID {
		t.Fatal("duplicate service", again)
	}
	params.LocalPort = port
	raw, _ := json.Marshal(params)
	if _, err := p.Call(t.Context(), "ports.start", raw); err == nil {
		t.Fatal("ignored an explicitly requested listener")
	}
	if saved := callForward(t, p, "saved", nil); len(saved) != 1 || saved[0].LocalPort != 0 || saved[0].RemotePort != port || saved[0].ConnectionID != "" {
		t.Fatal(saved)
	}
	callForward(t, p, "stop", map[string]string{"id": f.ID})
	if saved := callForward(t, p, "saved", nil); len(saved) != 0 {
		t.Fatal(saved)
	}
}

func TestSavedMappingIsolation(t *testing.T) {
	root := t.TempDir()
	p := newPortForwards()
	p.savedDir = filepath.Join(root, workspaceMappings("A"))
	s := forwardSpec{Target: "alice@lab", SSHPort: 22, ConnectionID: "do-not-keep", Reverse: true, LocalPort: 9000}
	f := &portForward{spec: s}
	f.state.Store(&forwardUpdate{forwardStatus{Status: "running"}, 32123})
	p.remember(f)
	key := s.mappingKey()
	data, err := os.ReadFile(filepath.Join(p.savedDir, key+".json"))
	if err != nil || bytes.Contains(data, []byte(s.ConnectionID)) {
		t.Fatal("missing record or leaked SSH connection", err)
	}
	var saved savedMapping
	if json.Unmarshal(data, &saved) != nil || saved.ConnectionID != "" || saved.Key != key || saved.RemotePort != 0 {
		t.Fatal(saved)
	}
	other := newPortForwards()
	other.savedDir = filepath.Join(root, workspaceMappings("B"))
	if len(callForward(t, other, "saved", nil)) != 0 || p.forget("../other") == nil {
		t.Fatal("cross-workspace record")
	}
	if len(callForward(t, p, "forget", map[string]string{"key": key})) != 0 {
		t.Fatal("record not forgotten")
	}
}

func TestServiceStaysOnAuthorizedLoopback(t *testing.T) {
	ln, err := net.ListenTCP("tcp6", &net.TCPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if conn, err := dialTCPService(t.Context(), port); err == nil {
		defer conn.Close()
		if conn.RemoteAddr().(*net.TCPAddr).IP.String() != loopback {
			t.Fatal("connected outside the approved address", conn.RemoteAddr())
		}
	}
}
