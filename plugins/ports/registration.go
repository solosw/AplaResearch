package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"

	"github.com/solosw/AplaResearch/sdk"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

func hostCall(in *bufio.Scanner, out *json.Encoder, method string, params any) (json.RawMessage, error) {
	if err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": method, "method": method, "params": params}); err != nil {
		return nil, err
	}
	var reply struct {
		JSONRPC, ID string
		Result      json.RawMessage
		Error       *struct{ Message string }
	}
	if !in.Scan() || json.Unmarshal(in.Bytes(), &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != method {
		return nil, errors.New("桌面响应无效")
	}
	if reply.Error != nil {
		return nil, errors.New(reply.Error.Message)
	}
	if len(reply.Result) == 0 {
		return nil, errors.New("桌面未返回结果")
	}
	return reply.Result, nil
}

type registration struct {
	Caller string                     `json:"caller"`
	Params map[string]json.RawMessage `json:"params"`
}

func (r *registration) decode(raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > 8192 || dec.Decode(r) != nil || !sdk.ValidPluginID(r.Caller) || r.Caller == "ports" || len(r.Caller) > 255 {
		return errors.New("端口映射注册来源或参数无效")
	}
	_, err := mappingSpec(r.Params, true)
	return err
}

// Reject private fields, even when the caller uses different capitalization.
func mappingSpec(args map[string]json.RawMessage, draft bool) (forwardSpec, error) {
	var s forwardSpec
	for key, value := range args {
		switch key {
		case "target", "sshPort", "reverse", "localPort", "remotePort":
		case "connectionId":
			if draft {
				return s, errors.New("草稿不能指定会话")
			}
		default:
			return s, errors.New("不支持的端口映射参数")
		}
		if string(value) == "null" {
			return s, errors.New("参数不能为空值")
		}
	}
	if !draft && len(args) != 6 {
		return s, errors.New("缺少端口映射参数")
	}
	raw, err := json.Marshal(args)
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return s, errors.New("端口映射参数无效")
	}
	if draft && (args["target"] != nil || args["sshPort"] != nil) && (s.Target == "" || s.SSHPort == 0) {
		return s, errors.New("草稿须同时指定服务器和 SSH 端口")
	}
	return s, s.validate(draft)
}

func remoteWorkspace(in *bufio.Scanner, out *json.Encoder) (bool, error) {
	raw, err := hostCall(in, out, "apla.connection.sshInfo", struct{}{})
	var info struct{ Remote *bool }
	if err != nil || json.Unmarshal(raw, &info) != nil || info.Remote == nil {
		return false, errors.New("无法确认工作区所在主机，请刷新连接")
	}
	return *info.Remote, nil
}

func prepareStart(in *bufio.Scanner, out *json.Encoder, args map[string]json.RawMessage) error {
	raw := args["ssh"]
	delete(args, "ssh")
	s, err := mappingSpec(args, false)
	if err != nil {
		return err
	}
	want := sshchannel.Request{ID: s.ConnectionID, Server: s.Target, ServerPort: s.SSHPort, Local: sshchannel.Endpoint(s.endpoint(false)), Remote: sshchannel.Endpoint(s.endpoint(true))}
	var fields map[string]json.RawMessage
	var query sshchannel.Request
	if !exactObject(raw, &fields, "id", "server", "serverPort", "local", "remote") ||
		!exactObject(fields["local"], &query.Local, "operation", "host", "port", "preferred") ||
		!exactObject(fields["remote"], &query.Remote, "operation", "host", "port", "preferred") ||
		json.Unmarshal(raw, &query) != nil || query != want {
		return errors.New("SSH 授权目标与映射配置不一致")
	}
	channel, err := hostCall(in, out, "apla.connection.channel", want)
	if err != nil {
		return err
	}
	var grant channelGrant
	if json.Unmarshal(channel, &grant) != nil || !grant.Valid() || grant.Remote == nil {
		return errors.New("桌面未授权插件通道，请更新桌面、内核和两端插件")
	}
	args["channel"] = channel
	return nil
}

// Permission descriptors require all fields, including zero ports. Never let
// duplicate keys or null silently override a value approved on the desktop.
func exactObject(raw []byte, dst any, keys ...string) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	fields := make(map[string]bool, len(keys))
	for _, k := range keys {
		fields[k] = true
	}
	for dec.More() {
		k, err := dec.Token()
		name, ok := k.(string)
		var v json.RawMessage
		if err != nil || !ok || !fields[name] || dec.Decode(&v) != nil || string(v) == "null" {
			return false
		}
		delete(fields, name)
	}
	return len(fields) == 0 && json.Unmarshal(raw, dst) == nil
}
