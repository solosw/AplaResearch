// Package link defines the desktop-to-core protocol over a reliable duplex connection.
package link

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
)

// Version 2 replaces bundled installation with explicit core-side package paths.
const Version = 2

type Plugin struct {
	ID, Name, Description, Protocol, Executable, Version string
	Enabled                                              bool
	SettingsPage                                         bool   `json:",omitempty"`
	Usage, UsageEn                                       string `json:",omitempty"`
}
type Snapshot struct {
	Platform        string // Core GOOS-GOARCH. Empty on older v2 cores.
	Root, Workspace string
	Recent          []string
	OpenWorkspaces  []string // Missing on older v2 cores.
	Plugins         []Plugin
	Sidebars        []Sidebar        `json:",omitempty"`
	Themes          map[string]Theme `json:",omitempty"`
	Warning         string
}
type Request struct {
	Version              int
	Op, ID, Method, Path string
	Enabled              bool
	Params               json.RawMessage
	HostCalls            bool    `json:",omitempty"`
	Workspace            *string `json:",omitempty"`
	ArchiveVersion       string  `json:",omitempty"`
	ArchiveSize          int64   `json:",omitempty"`
}
type Reply struct {
	Error        string
	Snapshot     *Snapshot
	Result       json.RawMessage
	Callback     *Request `json:",omitempty"`
	ArchiveReady bool     `json:",omitempty"`
}

var repositoryURL = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// IsRepository routes URL inputs to the repository validator, including unsupported schemes.
func IsRepository(req Request) bool {
	return (req.Op == "install" || req.Op == "update") && repositoryURL.MatchString(req.Path)
}

// Length framing avoids buffering any bytes of a protocol that follows the reply.
const maxHeader = 4 << 20

func Write(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) > maxHeader {
		return fmt.Errorf("control frame too large: %d", len(data))
	}
	if err = binary.Write(w, binary.BigEndian, uint32(len(data))); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
func Read(r io.Reader, v any) error {
	var n uint32
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return err
	}
	if n == 0 || n > maxHeader {
		return fmt.Errorf("invalid control frame length: %d", n)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
