// Package sdk serves AplaResearch plugins over newline-delimited JSON-RPC 2.0.
// Keep stdout exclusively for the protocol. Write diagnostic logs to stderr.
package sdk

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	initialize = "plugin.initialize"
	maxMessage = 1 << 20
	maxCalls   = 16
)

// Methods maps public method names to handlers. The SDK handles plugin.initialize.
type Methods map[string]Handler

// Handler receives an object or array, defaulting to {} when params is omitted.
// Return an *Error for a public error response. Other errors remain private.
type Handler func(host *Host, params json.RawMessage) (any, error)

// Error represents an RPC error returned by a plugin or a host method.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Serve runs a serial plugin on stdin and stdout until EOF or a transport error.
func Serve(methods Methods) error {
	return ServeIO(os.Stdin, os.Stdout, methods)
}

// ServeIO is Serve with explicit input and output streams. Writes must be
// delivered immediately because the host waits for each response.
func ServeIO(in io.Reader, out io.Writer, methods Methods) error {
	methods = maps.Clone(methods)
	names := slices.AppendSeq([]string{}, maps.Keys(methods))
	slices.Sort(names)
	for _, name := range names {
		if strings.TrimSpace(name) == "" || !utf8.ValidString(name) || name == initialize || methods[name] == nil {
			return fmt.Errorf("invalid plugin method %q", name)
		}
	}
	scan := bufio.NewScanner(in)
	scan.Buffer(nil, maxMessage)
	initialized := false
	for scan.Scan() {
		line := scan.Bytes()
		var msg map[string]json.RawMessage
		var method string
		var result any
		var failure *Error
		decodeErr := json.Unmarshal(line, &msg)
		id, params := msg["id"], msg["params"]
		if params == nil {
			params = json.RawMessage("{}")
		}
		switch {
		case !utf8.Valid(line) || decodeErr != nil && !json.Valid(line):
			id, failure = nil, &Error{-32700, "Parse error"}
		case decodeErr != nil || string(msg["jsonrpc"]) != `"2.0"` || msg["result"] != nil || msg["error"] != nil ||
			json.Unmarshal(msg["method"], &method) != nil || method == "":
			id, failure = nil, &Error{-32600, "Invalid Request"}
		case id == nil:
			// The host only issues calls. Ignore notifications without side effects.
			continue
		case !strings.ContainsRune(`"-0123456789`, rune(id[0])):
			id, failure = nil, &Error{-32600, "Invalid request id"}
		case params[0] != '{' && params[0] != '[':
			failure = &Error{-32602, "Invalid params"}
		case method == initialize:
			result = map[string][]string{"methods": names}
			initialized = true
		case methods[method] == nil:
			failure = &Error{-32601, "Method not found"}
		case !initialized:
			failure = &Error{-32002, "Plugin not initialized"}
		default:
			call := &exchange{in: scan, out: out}
			value, err := methods[method](&Host{call}, params)
			call.mu.Lock()
			call.in = nil
			broken := call.broken
			call.mu.Unlock()
			if broken != nil {
				return broken
			}
			if err != nil && !errors.As(err, &failure) {
				failure = &Error{-32603, "Internal error"}
			}
			result = value
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": id}
		if failure != nil {
			reply["error"] = failure
		} else {
			reply["result"] = result
		}
		data, err := json.Marshal(reply)
		if err != nil || len(data) >= maxMessage {
			delete(reply, "result")
			reply["error"] = &Error{-32603, "Cannot encode response within 1 MiB"}
			data, _ = json.Marshal(reply)
		}
		if err := writeLine(out, data); err != nil {
			return err
		}
	}
	return scan.Err()
}

func writeLine(w io.Writer, data []byte) error {
	if len(data) >= maxMessage {
		return errors.New("JSON-RPC message exceeds size limit")
	}
	n, err := w.Write(append(data, '\n'))
	if err == nil && n != len(data)+1 {
		return io.ErrShortWrite
	}
	return err
}

var hostMethod = regexp.MustCompile(`^apla[.][a-zA-Z0-9_-]+[.][a-zA-Z0-9_-]+$`)

// Host is valid only during its handler.
type Host struct{ *exchange }

// Copies of Host share both the callback budget and the lifetime of the call.
type exchange struct {
	mu     sync.Mutex
	in     *bufio.Scanner
	out    io.Writer
	calls  int
	broken error
}

// Call invokes a host method and decodes its result into a pointer. Pass nil
// params for {} and nil result to discard the response. The host permits up to
// 16 calls per handler. A host error is returned as *Error.
func (h *Host) Call(method string, params, result any) error {
	if h.exchange == nil {
		return errors.New("uninitialized host")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.in == nil || h.broken != nil {
		return errors.New("host call outside active request")
	}
	if h.calls >= maxCalls {
		return errors.New("host call limit reached")
	}
	if !hostMethod.MatchString(method) {
		return errors.New("invalid host method")
	}
	if params == nil {
		params = struct{}{}
	}
	args, err := json.Marshal(params)
	if err != nil || args[0] != '{' && args[0] != '[' {
		return errors.New("host params must be a JSON object or array")
	}
	id := "host-" + strconv.Itoa(h.calls+1)
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(args)})
	if err != nil || len(data) >= maxMessage {
		return errors.New("cannot encode host request within 1 MiB")
	}
	h.calls++
	if err := writeLine(h.out, data); err != nil {
		h.broken = err
		return err
	}
	// A malformed reply loses synchronization. Stop even if the handler
	// ignores this error, so no subsequent request consumes the wrong line.
	if !h.in.Scan() {
		h.broken = h.in.Err()
		if h.broken == nil {
			h.broken = io.ErrUnexpectedEOF
		}
		return h.broken
	}
	var reply map[string]json.RawMessage
	var got string
	line := h.in.Bytes()
	if !utf8.Valid(line) || json.Unmarshal(line, &reply) != nil || string(reply["jsonrpc"]) != `"2.0"` ||
		json.Unmarshal(reply["id"], &got) != nil || got != id || reply["method"] != nil || reply["params"] != nil ||
		(reply["result"] == nil) == (reply["error"] == nil) {
		h.broken = errors.New("invalid host response")
		return h.broken
	}
	if raw := reply["error"]; raw != nil {
		var e struct {
			Code    *int
			Message *string
		}
		if json.Unmarshal(raw, &e) != nil || e.Code == nil || e.Message == nil {
			h.broken = errors.New("invalid host error")
			return h.broken
		}
		return &Error{*e.Code, *e.Message}
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply["result"], result)
}
