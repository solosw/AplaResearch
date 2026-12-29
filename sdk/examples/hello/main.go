// Command hello is a minimal AplaResearch plugin. Build with go build -o hello .
package main

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/solosw/AplaResearch/sdk"
)

func main() {
	if err := sdk.Serve(sdk.Methods{"hello": hello, "workspace": workspace}); err != nil {
		log.Fatal(err)
	}
}

func hello(_ *sdk.Host, params json.RawMessage) (any, error) {
	var args struct{ Name string }
	if json.Unmarshal(params, &args) != nil || strings.TrimSpace(args.Name) == "" {
		return nil, &sdk.Error{Code: -32602, Message: "name 必须是非空字符串"}
	}
	return map[string]string{"message": "你好，" + args.Name + "！"}, nil
}

func workspace(host *sdk.Host, _ json.RawMessage) (any, error) {
	var info json.RawMessage
	if err := host.Call("apla.workspace.current", nil, &info); err != nil {
		return nil, err
	}
	return info, nil
}
