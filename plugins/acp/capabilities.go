package main

import (
	"encoding/json"
	"slices"
	"strings"
)

type agentCapabilities struct {
	LoadSession         bool
	MCPCapabilities     struct{ HTTP, SSE bool }
	SessionCapabilities struct{ SystemPrompt json.RawMessage }
	Session             struct {
		SystemPrompt json.RawMessage
		Prompt       struct{ Skill json.RawMessage }
	}
	PromptCapabilities struct {
		Skill json.RawMessage
		Image bool
	}
}

func advertised(primary, fallback json.RawMessage) bool {
	if len(primary) == 0 {
		primary = fallback
	}
	return string(primary) == "true" || len(primary) > 0 && primary[0] == '{'
}

func (caps agentCapabilities) canOverride() bool {
	raw := caps.SessionCapabilities.SystemPrompt
	if len(raw) == 0 {
		raw = caps.Session.SystemPrompt
	}
	var support struct {
		Override bool
		Mode     struct{ Override json.RawMessage }
	}
	return json.Unmarshal(raw, &support) == nil && (support.Override || advertised(support.Mode.Override, nil))
}

func (caps agentCapabilities) sessionParams(cwd string, resume *agentResume) map[string]any {
	p := map[string]any{"cwd": cwd, "mcpServers": []map[string]any{}}
	if resume != nil {
		if servers := resume.Servers; len(servers) > 0 {
			enabled := make([]map[string]any, 0, len(servers))
			for _, s := range servers {
				if s["type"] == "http" && !caps.MCPCapabilities.HTTP || s["type"] == "sse" && !caps.MCPCapabilities.SSE {
					continue
				}
				enabled = append(enabled, s)
			}
			p["mcpServers"] = enabled
		}
		if resume.SystemPrompt != "" && advertised(caps.SessionCapabilities.SystemPrompt, caps.Session.SystemPrompt) {
			mode := "append"
			if resume.Override && caps.canOverride() {
				mode = "override"
			}
			p["systemPrompt"] = map[string]any{"mode": mode, "content": []map[string]string{{"type": "text", "text": resume.SystemPrompt}}}
		}
	}
	return p
}

func (caps agentCapabilities) blocks(cwd string, a agentAction, commands []slashCommand, nativePrompt bool) ([]map[string]string, error) {
	text := a.Text
	if a.Prompt != nil {
		p := *a.Prompt
		p.NativePrompt = nativePrompt
		if strings.HasPrefix(strings.TrimSpace(text), "/") {
			name := strings.Fields(text)[0]
			for _, cmd := range commands {
				if "/"+cmd.Name != name {
					continue
				}
				if cmd.Type == "skill" && advertised(caps.Session.Prompt.Skill, caps.PromptCapabilities.Skill) {
					blocks := []map[string]string{{"type": "skill", "name": cmd.Name}}
					if args := strings.TrimSpace(strings.TrimSpace(text)[len(name):]); args != "" {
						blocks = append(blocks, map[string]string{"type": "text", "text": args})
					}
					return blocks, nil
				}
				return []map[string]string{{"type": "text", "text": text}}, nil
			}
		}
		var err error
		text, err = extensionPrompt(cwd, p)
		if err != nil {
			return nil, err
		}
	}
	return []map[string]string{{"type": "text", "text": text}}, nil
}

type sessionChoice struct {
	Value       string          `json:"value"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Options     []sessionChoice `json:"options,omitempty"`
}

type sessionOption struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue string          `json:"currentValue"`
	Options      []sessionChoice `json:"options"`
	legacy       bool
}

// Keep picker values as strings inside the UI. ACP booleans must stay typed
// on the wire, including false. Ignore unsupported option types.
func (o *sessionOption) UnmarshalJSON(data []byte) error {
	type optionFields sessionOption
	var wire struct {
		optionFields
		CurrentValue json.RawMessage `json:"currentValue"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*o = sessionOption(wire.optionFields)
	switch o.Type {
	case "boolean":
		switch string(wire.CurrentValue) {
		case "true", "false":
			o.CurrentValue = string(wire.CurrentValue)
		default:
			*o = sessionOption{}
		}
	case "select":
		if len(wire.CurrentValue) > 0 {
			return json.Unmarshal(wire.CurrentValue, &o.CurrentValue)
		}
	}
	return nil
}

type slashCommand struct {
	Type        string                 `json:"type,omitempty"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Hint        string                 `json:"hint,omitempty"`
	Input       *struct{ Hint string } `json:"input,omitempty"`
}

type sessionModes struct {
	CurrentModeID  string
	AvailableModes []struct{ ID, Name, Description string }
}

type sessionConfig struct {
	ConfigOptions []sessionOption
	Modes         sessionModes
	Models        struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name, Description string }
	}
	AvailableCommands []slashCommand
}

type sessionUpdate struct {
	SessionUpdate, ToolCallID, Title, Status, Kind string
	Content, RawInput, RawOutput                   json.RawMessage
	Meta                                           json.RawMessage `json:"_meta"`
	Entries                                        json.RawMessage
	updateFields
	sessionModes
	usageFields
	Usage json.RawMessage
	sessionConfig
}

// Usage notifications describe window occupancy. Prompt result billing totals
// must never be used here. Some adapters nest the same fields under "usage".
type usageFields struct {
	Used, Size, InputTokens, ContextWindow, Window json.RawMessage
	LegacyInputTokens                              json.RawMessage `json:"input_tokens"`
	LegacyContextWindow                            json.RawMessage `json:"context_window"`
}

func tokenCount(values ...json.RawMessage) int64 {
	for _, raw := range values {
		var n json.Number
		if len(raw) == 0 || json.Unmarshal(raw, &n) != nil {
			continue
		}
		if count, err := n.Int64(); err == nil {
			return count
		}
	}
	return -1
}

func (u sessionUpdate) contextUsage() (event, bool) {
	var nested usageFields
	if len(u.Usage) != 0 {
		json.Unmarshal(u.Usage, &nested)
	}
	// Older adapters report size as {current,limit}.
	var legacy struct{ Current, Limit json.RawMessage }
	if len(u.Size) > 0 && u.Size[0] == '{' {
		json.Unmarshal(u.Size, &legacy)
	}
	used := tokenCount(u.Used, legacy.Current, u.InputTokens, u.LegacyInputTokens, nested.Used, nested.InputTokens, nested.LegacyInputTokens)
	size := tokenCount(u.Size, legacy.Limit, u.ContextWindow, u.LegacyContextWindow, u.Window, nested.Size, nested.ContextWindow, nested.LegacyContextWindow, nested.Window)
	return event{Kind: "usage", Used: used, Size: size}, used >= 0 && size > 0
}

// configOptions is a complete snapshot, but agents can advertise a separate
// legacy picker in session/new or session/load only.
func (s *sessionConfig) apply(next sessionConfig) {
	if next.ConfigOptions != nil {
		s.ConfigOptions = next.ConfigOptions
	}
	if next.Modes.AvailableModes != nil {
		s.Modes.AvailableModes = next.Modes.AvailableModes
	}
	if next.Modes.CurrentModeID != "" {
		s.Modes.CurrentModeID = next.Modes.CurrentModeID
	}
	if next.Models.AvailableModels != nil {
		s.Models = next.Models
	}
	if next.AvailableCommands != nil {
		s.AvailableCommands = next.AvailableCommands
	}
}

func (s *sessionConfig) setCurrent(id, value string) {
	for i, opt := range s.ConfigOptions {
		if opt.ID == id {
			s.ConfigOptions[i].CurrentValue = value
			return
		}
	}
	switch id {
	case "mode":
		s.Modes.CurrentModeID = value
	case "model":
		s.Models.CurrentModelID = value
	}
}

func (s sessionConfig) options() []sessionOption {
	var result []sessionOption
	for _, opt := range s.ConfigOptions {
		if opt.ID == "" {
			continue
		}
		if opt.Type == "boolean" {
			opt.Options = []sessionChoice{{Value: "false", Name: "关闭"}, {Value: "true", Name: "开启"}}
		} else if opt.Type != "select" {
			continue
		}
		var choices []sessionChoice
		for _, value := range opt.Options {
			if value.Options != nil {
				choices = append(choices, value.Options...)
			} else {
				choices = append(choices, value)
			}
		}
		if len(choices) == 0 {
			continue
		}
		opt.Options = choices
		if opt.Category == "" {
			opt.Category = opt.ID
		}
		result = append(result, opt)
	}
	for _, category := range []string{"mode", "model"} {
		if slices.ContainsFunc(result, func(o sessionOption) bool { return o.Category == category || o.ID == category }) {
			continue
		}
		o := sessionOption{ID: category, Category: category, Name: category, Type: "select", legacy: true}
		if category == "mode" {
			o.CurrentValue = s.Modes.CurrentModeID
			for _, v := range s.Modes.AvailableModes {
				o.Options = append(o.Options, sessionChoice{Value: v.ID, Name: v.Name, Description: v.Description})
			}
		} else {
			o.CurrentValue = s.Models.CurrentModelID
			for _, v := range s.Models.AvailableModels {
				o.Options = append(o.Options, sessionChoice{Value: v.ModelID, Name: v.Name, Description: v.Description})
			}
		}
		if len(o.Options) > 0 {
			result = append(result, o)
		}
	}
	return result
}

func optionRequest(options []sessionOption, session string, a agentAction) (string, map[string]any) {
	for _, o := range options {
		if o.ID != a.ID || !slices.ContainsFunc(o.Options, func(v sessionChoice) bool { return v.Value == a.Text }) {
			continue
		}
		if o.Type == "boolean" {
			return "session/set_config_option", map[string]any{"sessionId": session, "configId": o.ID, "type": "boolean", "value": a.Text == "true"}
		}
		if o.legacy {
			return "session/set_" + o.Category, map[string]any{"sessionId": session, o.Category + "Id": a.Text}
		}
		return "session/set_config_option", map[string]any{"sessionId": session, "configId": a.ID, "value": a.Text}
	}
	return "", nil
}

type sessionState struct {
	sessionConfig
	usage event
}

func (s *sessionState) update(u sessionUpdate) event {
	switch u.SessionUpdate {
	case "available_commands_update":
		s.AvailableCommands = u.AvailableCommands
		return commandEvent(s.AvailableCommands)
	case "config_option_update":
		s.apply(u.sessionConfig)
		return event{Kind: "config", Config: s.options()}
	case "current_mode_update":
		s.apply(sessionConfig{Modes: u.sessionModes})
		for i, opt := range s.ConfigOptions {
			if u.CurrentModeID != "" && (opt.Category == "mode" || opt.ID == "mode") {
				s.ConfigOptions[i].CurrentValue = u.CurrentModeID
				break
			}
		}
		return event{Kind: "config", Config: s.options()}
	case "usage_update":
		if e, ok := u.contextUsage(); ok {
			s.usage = e
			return e
		}
	}
	return event{}
}

func commandEvent(commands []slashCommand) event {
	for i, c := range commands {
		if c.Input != nil {
			commands[i].Hint = c.Input.Hint
			commands[i].Input = nil
		}
	}
	return event{Kind: "commands", Commands: commands}
}
