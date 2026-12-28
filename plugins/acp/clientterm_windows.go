package main

import (
	"context"
	"encoding/json"
	"errors"
)

// Only advertise client terminals when process-tree cleanup is available.
const clientTerminalSupported = false

type clientTerminals struct{}

func (*clientTerminals) close() {}
func (*clientTerminals) prepare(context.Context, string, string, json.RawMessage) (string, string, func() (any, error), error) {
	return "", "", nil, errors.New("当前平台不支持客户端终端")
}
