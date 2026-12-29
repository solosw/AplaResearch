package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/solosw/AplaResearch/sdk/rpc"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

func checkRegistrationRPC(t *testing.T, bin, data, log, workspace string) {
	t.Helper()
	const connID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var calls []string
	host := func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		calls = append(calls, method)
		switch method {
		case "apla.layout.registerPage":
			var page struct {
				ID, Region string
				Open       bool
				Data       registration
			}
			if json.Unmarshal(raw, &page) != nil || page.ID != "ports" || page.Region != "tab" || !page.Open || page.Data.Caller != "demo" || string(page.Data.Params["localPort"]) != "9123" || string(page.Data.Params["reverse"]) != "true" || page.Data.Params["confirmed"] != nil {
				return nil, errors.New("invalid draft")
			}
			return json.RawMessage(`{"ok":true}`), nil
		case "apla.connection.sshInfo":
			return json.RawMessage(`{"remote":false,"connections":[{"id":"ABCDEFGHIJKLMNOPQRSTUVWXYZ","name":"Lab","user":"alice","host":"lab","port":2222,"connected":true}]}`), nil
		case "apla.connection.channel":
			var c sshchannel.Request
			if json.Unmarshal(raw, &c) != nil || c.ID != connID || c.Remote.Host != loopback || c.Remote.Operation != "listen" || c.Remote.Port != 0 || c.Server != "alice@lab" || c.ServerPort != 2222 || c.Local.Port != 9123 || c.Remote.Preferred != 9123 {
				return nil, errors.New("invalid channel request")
			}
			return nil, errors.New("expired connection")
		}
		return nil, errors.New("unexpected callback")
	}
	call := func(method string, args any, result any) error {
		return rpc.CallWithHost(t.Context(), bin, data, log, workspace, method, args, result, host)
	}
	var info struct{ Connections []struct{ ID, Host string } }
	if err := call("ports.sshInfo", nil, &info); err != nil || len(info.Connections) != 1 || info.Connections[0].ID != connID || info.Connections[0].Host != "lab" {
		t.Fatal("sshInfo", err)
	}
	spec := map[string]any{"localPort": 9123, "target": "alice@lab", "sshPort": 2222, "reverse": true}
	args := map[string]any{"caller": "demo", "params": spec}
	var result struct{ Pending bool }
	if err := call("ports.register", args, &result); err != nil || !result.Pending {
		t.Fatal("missing pending registration", err)
	}
	for key, value := range map[string]any{"confirmed": false, "relay": true, "serverToServer": true, "channel": map[string]int{"port": 123}, "Channel": nil, "session": "x", "unknown": "x", "password": "x", "protocol": "udp"} {
		spec[key] = value
		if err := call("ports.register", args, nil); err == nil {
			t.Error("accepted disallowed draft field", key)
		}
		delete(spec, key)
	}
	spec["session"] = connID
	spec["remotePort"] = 0
	spec["connectionId"] = connID
	if err := call("ports.start", spec, nil); err == nil {
		t.Error("missing grant accepted")
	}
	spec["ssh"] = sshchannel.Request{ID: connID, Server: "alice@lab", ServerPort: 2222, Remote: sshchannel.Endpoint{Operation: "listen", Host: loopback, Preferred: 9123}, Local: sshchannel.Endpoint{Operation: "dial", Host: loopback, Port: 9123}}
	spec["channel"] = nil
	if err := call("ports.start", spec, nil); err == nil {
		t.Error("accepted page supplied channel")
	}
	delete(spec, "channel")
	if err := call("ports.start", spec, nil); err == nil || !strings.Contains(err.Error(), "expired connection") {
		t.Error("host rejection was ignored", err)
	}
	if strings.Join(calls, ",") != "apla.connection.sshInfo,apla.layout.registerPage,apla.connection.channel" {
		t.Fatal("unexpected host calls", calls)
	}
}

func TestChannelRequest(t *testing.T) {
	const query = `{"id":"ABCDEFGHIJKLMNOPQRSTUVWXYZ","server":"alice@lab","serverPort":2222,"remote":{"operation":"dial","host":"127.0.0.1","preferred":0,"port":8123},"local":{"operation":"listen","host":"127.0.0.1","preferred":8123,"port":0}}`
	const secret = "ZYXWVUTSRQPONMLKJIHGFEDCBA"
	const reply = `{"jsonrpc":"2.0","id":"apla.connection.channel","result":{"port":42100,"secret":"ZYXWVUTSRQPONMLKJIHGFEDCBA","remote":true}}`
	run := func(q, response string) (string, json.RawMessage, error) {
		var args map[string]json.RawMessage
		if err := json.Unmarshal([]byte(`{"connectionId":"ABCDEFGHIJKLMNOPQRSTUVWXYZ","target":"alice@lab","sshPort":2222,"remotePort":8123,"localPort":0,"reverse":false}`), &args); err != nil {
			t.Fatal(err)
		}
		args["ssh"] = json.RawMessage(q)
		var out bytes.Buffer
		err := prepareStart(bufio.NewScanner(strings.NewReader(response)), json.NewEncoder(&out), args)
		return out.String(), args["channel"], err
	}
	for _, bad := range []string{
		strings.Replace(query, "127.0.0.1", "0.0.0.0", 1), strings.Replace(query, "8123", "8124", 1), strings.Replace(query, "dial", "listen", 1),
		strings.Replace(query, `"port":0`, `"port":22`, 1), strings.Replace(query, `"preferred":0,`, "", 1), strings.Replace(query, `"preferred":0`, `"preferred":null`, 1),
		strings.Replace(query, "{", `{"host":"bad",`, 1), strings.Replace(query, "{", `{"extra":0,`, 1),
	} {
		if out, grant, err := run(bad, reply); err == nil || out != "" || grant != nil {
			t.Errorf("invalid endpoint reached host %q", bad)
		}
	}
	if _, grant, err := run(query, strings.Replace(reply, `,"remote":true`, "", 1)); err == nil || grant != nil {
		t.Fatal("missing workspace side accepted")
	}
	out, raw, err := run(query, reply)
	var grant channelGrant
	if err != nil || !strings.Contains(out, "apla.connection.channel") || strings.Contains(out, secret) || json.Unmarshal(raw, &grant) != nil || grant.Secret != secret || grant.Port != 42100 || !*grant.Remote {
		t.Fatal("invalid channel grant", err)
	}
}

func TestDraftValidation(t *testing.T) {
	for _, raw := range []string{`{"remotePort":8123}`, `{"reverse":true,"localPort":8123}`} {
		var r registration
		if err := r.decode([]byte(`{"caller":"demo","params":` + raw + "}")); err != nil {
			t.Fatal(err)
		}
	}
	for _, extra := range []string{`"connectionId":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"`, `"label":"anything"`, `"mode":"direct"`, `"ssh":{}`, `"target":"alice@lab"`, `"localPort":65536`, `"reverse":true`} {
		var r registration
		if err := r.decode([]byte(`{"caller":"demo","params":{"remotePort":8123,` + extra + "}}")); err == nil {
			t.Fatal(extra)
		}
	}
}
