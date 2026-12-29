// Package link defines the desktop-to-core protocol over a reliable duplex connection.
package link

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"slices"
)

// Version is the desktop-to-core protocol version. ZIP transfers use ArchiveOp.
const Version = 2

const MaxPluginIconSize = 32 << 10

// DecodePluginIcon bounds both the transport and the decoded bitmap.
func DecodePluginIcon(data []byte) (image.Image, error) {
	if len(data) == 0 || len(data) > MaxPluginIconSize {
		return nil, fmt.Errorf("插件图标必须是非空且不超过 32 KiB 的 PNG 文件")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 256 || config.Height > 256 {
		return nil, fmt.Errorf("插件图标必须是宽高均不超过 256 像素的 PNG 图片")
	}
	r := bytes.NewReader(data)
	img, err := png.Decode(r)
	if err != nil || r.Len() != 0 {
		return nil, fmt.Errorf("插件图标 PNG 数据无效")
	}
	return img, nil
}

type Plugin struct {
	NameEn, DescriptionEn                                string   `json:",omitempty"`
	Editor                                               bool     `json:",omitempty"`
	GroupMethod                                          string   `json:",omitempty"`
	Dependencies                                         []string `json:",omitempty"`
	Icon                                                 string   `json:",omitempty"` // Standard base64 PNG, omitted on older cores.
	Persistent                                           bool     `json:",omitempty"`
	ID, Name, Description, Protocol, Executable, Version string
	Enabled                                              bool
	DependencyBlocked                                    bool   `json:",omitempty"` // Configured on, but a prerequisite is unavailable.
	SettingsPage                                         bool   `json:",omitempty"`
	Usage, UsageEn                                       string `json:",omitempty"`
}

func (p Plugin) Equal(q Plugin) bool {
	return p.Editor == q.Editor && p.GroupMethod == q.GroupMethod && p.NameEn == q.NameEn && p.DescriptionEn == q.DescriptionEn &&
		p.ID == q.ID && p.Name == q.Name && p.Description == q.Description && p.Version == q.Version &&
		p.Protocol == q.Protocol && p.Executable == q.Executable && p.Enabled == q.Enabled && p.DependencyBlocked == q.DependencyBlocked && p.Persistent == q.Persistent &&
		p.SettingsPage == q.SettingsPage && p.Usage == q.Usage && p.UsageEn == q.UsageEn && p.Icon == q.Icon && slices.Equal(p.Dependencies, q.Dependencies)
}

type Snapshot struct {
	PluginDependencies bool   `json:",omitempty"`
	Platform           string // Core GOOS-GOARCH. Empty on older v2 cores.
	Root, Workspace    string
	Recent             []string
	OpenWorkspaces     []string // Missing on older v2 cores.
	PageLeases         bool     `json:",omitempty"`
	Plugins            []Plugin
	Sidebars           []Sidebar        `json:",omitempty"`
	Themes             map[string]Theme `json:",omitempty"`
	Warning            string
}
type Request struct {
	Version              int
	Op, ID, Method, Path string
	Enabled              bool
	Activation           []ActivationItem `json:",omitempty"`
	Params               json.RawMessage
	HostCalls            bool    `json:",omitempty"`
	Workspace            *string `json:",omitempty"`
	PluginVersion        string  `json:",omitempty"`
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

// Length framing avoids buffering any bytes of a protocol that follows the reply.
const maxHeader = 4 << 20

func Write(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// Optional artwork must never push an otherwise valid snapshot over the
	// frame limit. Keep the original snapshot intact for other callers.
	if reply, ok := v.(Reply); ok && reply.Snapshot != nil && len(data) > maxHeader {
		s := *reply.Snapshot
		s.Plugins = slices.Clone(s.Plugins)
		remaining := len(data)
		for i := len(s.Plugins) - 1; i >= 0 && remaining > maxHeader; i-- {
			if icon := s.Plugins[i].Icon; icon != "" {
				remaining -= len(icon) + len(`"Icon":"",`)
				s.Plugins[i].Icon = ""
			}
		}
		reply.Snapshot = &s
		data, err = json.Marshal(reply)
		if err != nil {
			return err
		}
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
