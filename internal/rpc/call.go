// Package rpc runs plugins over newline-delimited JSON-RPC.
package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxMessageSize = 1 << 20
	maxHostCalls   = 16
)

var hostMethod = regexp.MustCompile(`^apla[.][a-zA-Z0-9_-]+[.][a-zA-Z0-9_-]+$`)

type hostFunc = func(context.Context, string, json.RawMessage) (json.RawMessage, error)

// RemoteError is a valid JSON-RPC error response. The transport is still usable.
type RemoteError struct {
	Method  string
	Code    int
	Message string
}

func (e *RemoteError) Error() string {
	return fmt.Sprintf("%s: RPC error %d: %s", e.Method, e.Code, e.Message)
}

func exchange(ctx context.Context, out io.Writer, in *bufio.Scanner, id int, method string, params any, host hostFunc) (json.RawMessage, error) {
	if params == nil {
		params = struct{}{}
	}
	if err := json.NewEncoder(out).Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, fmt.Errorf("send %s: %w", method, err)
	}
	for calls := 0; in.Scan(); calls++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var msg map[string]json.RawMessage
		if err := json.Unmarshal(in.Bytes(), &msg); err != nil {
			return nil, fmt.Errorf("decode %s response: %w", method, err)
		}
		if !utf8.Valid(in.Bytes()) || string(msg["jsonrpc"]) != `"2.0"` {
			return nil, fmt.Errorf("invalid JSON-RPC message during %s", method)
		}
		if msg["method"] != nil {
			if host == nil {
				return nil, fmt.Errorf("host calls disabled during %s", method)
			}
			if calls >= maxHostCalls {
				return nil, fmt.Errorf("too many host calls during %s", method)
			}
			if err := replyToPlugin(ctx, out, msg, host); err != nil {
				return nil, err
			}
			continue
		}
		if msg["params"] != nil || string(msg["id"]) != strconv.Itoa(id) || (msg["result"] == nil) == (msg["error"] == nil) {
			return nil, fmt.Errorf("invalid JSON-RPC response to %s (expected id %d)", method, id)
		}
		if msg["error"] != nil {
			var remote struct {
				Code    *int
				Message *string
			}
			if json.Unmarshal(msg["error"], &remote) != nil || remote.Code == nil || remote.Message == nil {
				return nil, fmt.Errorf("invalid JSON-RPC error from %s", method)
			}
			return nil, &RemoteError{Method: method, Code: *remote.Code, Message: *remote.Message}
		}
		return msg["result"], nil
	}
	if err := in.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", method, err)
	}
	return nil, fmt.Errorf("read %s: %w", method, io.ErrUnexpectedEOF)
}

func replyToPlugin(ctx context.Context, out io.Writer, msg map[string]json.RawMessage, host hostFunc) error {
	id, params := msg["id"], msg["params"]
	var method string
	if len(id) == 0 || !strings.ContainsRune(`"-0123456789`, rune(id[0])) || msg["result"] != nil || msg["error"] != nil ||
		json.Unmarshal(msg["method"], &method) != nil || method == "" {
		return errors.New("invalid JSON-RPC host request")
	}
	if params == nil {
		params = json.RawMessage("{}")
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": id}
	fail := func(code int, message string) {
		reply["error"] = map[string]any{"code": code, "message": message}
	}
	switch {
	case !hostMethod.MatchString(method):
		fail(-32601, "Method not found")
	case params[0] != '{' && params[0] != '[':
		fail(-32602, "Invalid params")
	default:
		result, err := host(ctx, method, params)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case err != nil:
			fail(-32000, err.Error())
		case len(result) >= maxMessageSize || !json.Valid(result):
			fail(-32603, "Invalid host result")
		default:
			reply["result"] = result
		}
	}
	line, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if len(line) >= maxMessageSize {
		return errors.New("host reply too large")
	}
	_, err = out.Write(append(line, '\n'))
	return err
}

func registeredMethods(raw json.RawMessage) ([]string, error) {
	var registration struct {
		Methods []string `json:"methods"`
	}
	if json.Unmarshal(raw, &registration) != nil || registration.Methods == nil || slices.Contains(registration.Methods, "") {
		return nil, errors.New("plugin.initialize: invalid methods list")
	}
	return registration.Methods, nil
}

func configure(cmd *exec.Cmd, dataPath, workspace string, log *os.File) {
	cmd.Dir = dataPath
	cmd.Env = []string{}
	if workspace != "" {
		cmd.Env = append(cmd.Env, "APLA_WORKSPACE="+workspace)
	}
	cmd.Stderr = log
}

// Call initializes a new plugin and invokes one advertised method. An empty method
// returns the full registration. A nil result discards the response payload.
func Call(ctx context.Context, executable, dataPath, logPath, workspace, method string, params, result any) error {
	return CallWithHost(ctx, executable, dataPath, logPath, workspace, method, params, result, nil)
}

// CallWithHost allows a plugin to request built-in methods during a registered
// call. The host must authorize individual methods and respect ctx cancellation.
func CallWithHost(ctx context.Context, executable, dataPath, logPath, workspace, method string, params, result any, host hostFunc) (err error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, executable)
	configure(cmd, dataPath, workspace, log)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	// A descendant may keep a pipe open after CommandContext kills the plugin.
	stop := context.AfterFunc(ctx, func() { stdin.Close(); stdout.Close() })
	defer func() {
		defer stop()
		stdin.Close()
		if err != nil {
			_ = cmd.Process.Kill()
		}
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if waitErr != nil && (err == nil || errors.Is(err, io.ErrUnexpectedEOF)) {
			err = fmt.Errorf("plugin exited: %w", waitErr)
		}
	}()
	in := bufio.NewScanner(stdout)
	in.Buffer(nil, maxMessageSize)
	raw, err := exchange(ctx, stdin, in, 1, "plugin.initialize", nil, nil)
	if err != nil {
		return err
	}
	methods, err := registeredMethods(raw)
	if err != nil {
		return err
	}
	if method != "" {
		if !slices.Contains(methods, method) {
			return fmt.Errorf("unregistered plugin method %q", method)
		}
		if method == "plugin.initialize" {
			host = nil
		}
		raw, err = exchange(ctx, stdin, in, 2, method, params, host)
		if err != nil {
			return err
		}
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(raw, result)
}
