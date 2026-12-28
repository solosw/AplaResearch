package pages

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"aplaresearch/internal/link"
	"aplaresearch/internal/transport"
	"aplaresearch/internal/vault"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const sshPrefix = "SSH · "

var errUnlockSSH = errors.New("SSH vault unlock failed")

// Only connection metadata belongs in desktop preferences.
type sshProfile struct {
	Name, Target, Auth, KeyPath, Fingerprint string
	Port                                     int
	Remember                                 bool   `json:"SavedCredential,omitempty"`
	DeviceID                                 string `json:",omitempty"`
	SkipPassword                             bool   `json:",omitempty"`
	LegacyPassword                           bool   `json:"Remember,omitempty"`
	SyncPlugins                              bool   `json:",omitempty"`
}

func (p sshProfile) sshPort() int {
	if p.Port == 0 {
		return 22
	}
	return p.Port
}

func (p sshProfile) address() string {
	if p.sshPort() == 22 {
		return p.Target
	}
	return p.Target + ":" + strconv.Itoa(p.Port)
}

func (p sshProfile) host() string {
	_, host, _ := strings.Cut(p.Target, "@")
	return host
}

type sshState struct {
	interrupt                           *link.Client
	endpoint                            string
	mode                                string
	index                               int
	reveal                              bool
	name, host, user, port, path        widget.Editor
	useKey                              bool
	secret, master, repeat              *widget.Editor
	createVault, importLegacy           bool
	remember, syncPlugins, movePassword widget.Bool
	manual                              bool
	fingerprint, problem                string
}

func (d *Desktop) clearSSHSecrets() {
	if d.ssh.interrupt != nil {
		d.ssh = sshState{}
	}
	// SetText alone leaves previous text recoverable through the editor's undo stack.
	for _, field := range []**widget.Editor{&d.ssh.secret, &d.ssh.master, &d.ssh.repeat} {
		if *field != nil {
			**field = widget.Editor{}
		}
		*field = &widget.Editor{SingleLine: true, Mask: '•', InputHint: key.HintPassword}
	}
}

func (d *Desktop) sshConnected(passwordWarning string) {
	d.clearSSHSecrets()
	d.connectionError = ""
	if passwordWarning == "" && d.ssh.mode == "dial" {
		i := d.ssh.index
		p := d.prefs.Servers[i]
		optedOut := d.useDevice(p) && !d.ssh.remember.Value && !p.SkipPassword
		changed := p.Remember != d.ssh.remember.Value || d.passwords.saving.DeviceID != "" || optedOut
		if changed && p.passwordAccount() != "" && d.passwords.forProfile(p).available {
			d.setRemember(i, d.ssh.remember.Value)
		}
	}
	if passwordWarning == "" && d.passwords.saving.Remember {
		// The user may have removed the profile in another window while
		// the credential was being saved, or committing the opt-in may have failed.
		d.retirePassword(d.passwords.saving)
	}
	d.passwords.saving = sshProfile{}
	d.ssh = sshState{}
}

func (d *Desktop) sshFailed(err error) {
	if errors.Is(err, errCandidateDisconnected) {
		d.retirePassword(d.passwords.saving)
	}
	d.passwords.saving = sshProfile{}
	d.clearSSHSecrets()
	s := &d.ssh
	if s.mode != "dial" {
		return
	}
	var keyErr *transport.HostKeyError
	switch {
	case errors.As(err, &keyErr):
		if keyErr.Changed || d.prefs.Servers[s.index].Fingerprint != "" {
			s.mode = "blocked"
		} else {
			d.connectionError = ""
			s.mode = "verify"
		}
		s.fingerprint = keyErr.Fingerprint
	case d.prefs.Servers[s.index].Fingerprint != "":
		s.mode = "auth"
		if !errors.Is(err, errUnlockSSH) {
			s.movePassword.Value = false
			if s.importLegacy {
				s.remember.Value = false
			}
			s.manual, s.importLegacy = true, false
		}
	default:
		s.mode = "retry"
	}
	s.reveal = true
}

func (d *Desktop) editSSH(i int, p sshProfile) {
	d.clearSSHSecrets()
	d.ssh = sshState{mode: "edit", index: i, reveal: true, useKey: p.Auth == "key"}
	s := &d.ssh
	user, host, ok := strings.Cut(p.Target, "@")
	if !ok {
		host, user = p.Target, ""
	}
	for _, field := range []*widget.Editor{&s.name, &s.host, &s.user, &s.port, &s.path} {
		field.SingleLine = true
	}
	s.syncPlugins.Value = p.SyncPlugins
	s.name.SetText(p.Name)
	s.host.SetText(host)
	s.user.SetText(user)
	s.port.InputHint = key.HintNumeric
	s.port.SetText(strconv.Itoa(p.sshPort()))
	s.path.SetText(p.KeyPath)
}

func (d *Desktop) saveSSH() {
	s := &d.ssh
	host, user := strings.TrimSpace(s.host.Text()), strings.TrimSpace(s.user.Text())
	if inline, rest, ok := strings.Cut(host, "@"); ok {
		if inline == "" || user != "" && inline != user {
			s.problem = d.tr("请检查主机中的用户名与用户栏是否一致。", "The username in Host must match the User field.")
			return
		}
		user, host = inline, rest
	}
	port := 22
	if raw := strings.TrimSpace(s.port.Text()); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 {
			s.problem = d.tr("端口范围为 1 到 65535。", "Enter a port from 1 to 65535.")
			return
		}
		port = int(n)
	}
	p := sshProfile{Name: strings.TrimSpace(s.name.Text()), Target: user + "@" + host, Port: port, Auth: "password", SyncPlugins: s.syncPlugins.Value}
	if user == "" || strings.Contains(host, ":") || transport.ValidateTarget(p.address()) != nil {
		s.problem = d.tr("请输入主机名或 IPv4 地址和用户名，端口请单独填写。", "Enter a hostname or IPv4 address and a username. Enter the port separately.")
		return
	}
	if s.useKey {
		p.Auth, p.KeyPath = "key", strings.TrimSpace(s.path.Text())
		if p.KeyPath != "" && !filepath.IsAbs(p.KeyPath) && !strings.HasPrefix(p.KeyPath, "~/") {
			s.problem = d.tr("请填写私钥文件的绝对路径或以 ~/ 开头的路径。", "Use an absolute path or start with ~/")
			return
		}
	}
	if strings.Contains(p.Name, "PRIVATE KEY-----") || strings.Contains(p.KeyPath, "PRIVATE KEY-----") {
		s.problem = d.tr("请勿粘贴私钥内容。", "Do not paste private key contents.")
		return
	}
	for i, other := range d.prefs.Servers {
		if i != s.index && other.address() == p.address() {
			s.problem = d.tr("该用户和服务器已经保存。", "This user and server are already saved.")
			return
		}
		if strings.EqualFold(other.host(), host) && other.sshPort() == p.sshPort() && other.Fingerprint != "" {
			p.Fingerprint = other.Fingerprint
		}
	}
	var old sshProfile
	if s.index < 0 {
		d.prefs.Servers = append(d.prefs.Servers, p)
	} else {
		old = d.prefs.Servers[s.index]
		p.DeviceID = old.DeviceID
		same := p.passwordAccount() != "" && p.passwordAccount() == old.passwordAccount()
		p.Remember = same && old.Remember && p.KeyPath == ""
		p.LegacyPassword = same && old.LegacyPassword
		p.SkipPassword = same && old.SkipPassword
		if !p.Remember {
			p.DeviceID = ""
		}
		d.prefs.Servers[s.index] = p
	}
	s.problem = ""
	if d.savePrefs() && s.mode == "edit" {
		d.retirePassword(old)
		d.ssh = sshState{}
		d.connectionError = ""
	} else if s.mode == "edit" && s.problem == "" {
		s.problem = d.tr("保存服务器失败，请检查本机配置后重试。", "Could not save the server. Check local settings and retry.")
	}
}

func (d *Desktop) openSSH(i int) {
	d.connectionError = ""
	p := d.prefs.Servers[i]
	d.clearSSHSecrets()
	d.ssh = sshState{mode: "auth", index: i, reveal: true, secret: d.ssh.secret, master: d.ssh.master, repeat: d.ssh.repeat}
	d.ssh.path.SingleLine = true
	d.ssh.path.SetText(p.KeyPath)
	device := d.useDevice(p)
	available := d.passwords.forProfile(p).available
	d.ssh.remember.Value = p.passwordAccount() != "" && available && (p.Remember ||
		p.Auth == "password" && !p.SkipPassword && (device || d.passwords.store != nil))
	if !available && p.Remember {
		d.ssh.manual = true
		d.ssh.problem = d.passwordMessages().unavailable
	}
	if p.Fingerprint != "" && !device && d.passwords.store == nil {
		initialized, err := vault.Initialized()
		d.ssh.createVault = err == nil && !initialized
		if err != nil {
			d.ssh.problem = d.tr("无法读取应用数据库，请检查配置目录权限。", "Cannot read the app database. Check configuration directory permissions.")
		}
	}
	if p.Fingerprint == "" {
		if d.endpointClient(sshPrefix+p.address()) != nil {
			d.ssh.mode = "retry"
			return
		}
		d.submitSSH()
	}
}

func (d *Desktop) submitSSH() { d.dialSSH(false) }

func (d *Desktop) dialSSH(confirmed bool) {
	s := &d.ssh
	p := d.prefs.Servers[s.index]
	user, host, _ := strings.Cut(p.Target, "@")
	cfg := transport.Config{User: user, Host: host, Port: p.Port, Fingerprint: p.Fingerprint, CoreDir: d.sshCoreDir}
	var q sshCredentialRequest
	// First contact only obtains the host key. Credentials are entered after verification.
	if cfg.Fingerprint != "" {
		if s.remember.Value && d.passwords.forProfile(p).available {
			q.account, q.key, q.read = p.passwordAccount(), p.Auth == "key", p.Remember && !s.manual
			if s.importLegacy && p.LegacyPassword && !q.key {
				q.legacy = d.passwords.legacyGet
				if q.legacy == nil {
					q.legacy = vault.Get
				}
			}
			q.device = d.useDevice(p)
			q.move = q.read && !q.key && !q.device && s.movePassword.Value
			if !q.device && d.passwords.store == nil {
				q.master, q.create = s.master.Text(), s.createVault
				if strings.TrimSpace(q.master) == "" {
					s.problem = d.tr("请输入主密码。", "Enter your master password.")
					return
				}
				if q.create && q.master != s.repeat.Text() {
					s.problem = d.tr("两次输入的主密码不一致。", "Master passwords do not match.")
					return
				}
			}
		}
		if !q.read && q.legacy == nil {
			if p.Auth == "key" {
				cfg.KeyPath, cfg.Passphrase = strings.TrimSpace(s.path.Text()), s.secret.Text()
				if !filepath.IsAbs(cfg.KeyPath) && !strings.HasPrefix(cfg.KeyPath, "~/") || strings.Contains(cfg.KeyPath, "PRIVATE KEY-----") {
					s.problem = d.tr("请填写私钥文件的绝对路径或以 ~/ 开头的路径。", "Use an absolute path or start with ~/")
					return
				}
			} else if cfg.Password = s.secret.Text(); cfg.Password == "" {
				s.problem = d.tr("请输入登录密码。", "Enter your password.")
				return
			}
		}
	}
	s.mode, s.problem = "dial", ""
	d.clearSSHSecrets()
	d.startCore(sshPrefix+p.address(), &cfg, q, confirmed)
}

// A profile can be removed or edited while its SSH connection stays open.
func (d *Desktop) unlistedSSH() []string {
	var endpoints []string
	for _, endpoint := range d.liveEndpoints() {
		addr, ok := strings.CutPrefix(endpoint, sshPrefix)
		if ok && !slices.ContainsFunc(d.prefs.Servers, func(p sshProfile) bool { return p.address() == addr }) {
			endpoints = append(endpoints, endpoint)
		}
	}
	return endpoints
}

func (d *Desktop) clientRunning(client *link.Client) bool {
	return client != nil && slices.ContainsFunc(d.allSessions(), func(w *workspaceSession) bool {
		return w.client == client && d.sessionRunning(w)
	})
}

func Connection() Page {
	list := new(widget.List)
	list.Axis = layout.Vertical
	return Page{ID: "apla.connection", Title: "SSH 服务器", Description: "管理 SSH 服务器，切换本机与远端内核。", Draw: func(g C, d *Desktop) D {
		s := &d.ssh
		if s.interrupt != nil && d.endpointClient(s.endpoint) != s.interrupt {
			d.ssh = sshState{}
		}
		title := col(7, fixed(d.label(d.tr("SSH 服务器", "SSH servers"), 22, d.colors.Text, true)), fixed(d.sub(d.tr("连接 Linux 服务器时自动部署 apla-core。可在添加或编辑服务器时开启插件同步。切换主机会保留其他连接和工作区。", "Connections automatically deploy apla-core on Linux. Enable plugin sync when adding or editing a server. Switching hosts keeps other connections and workspaces open."))))
		entries := []W{d.serverRow(-1, sshProfile{Name: d.tr("本机", "Local")})}
		target := s.index + 2
		for i, p := range d.prefs.Servers {
			entries = append(entries, d.serverRow(i, p))
		}
		for _, endpoint := range d.unlistedSSH() {
			entries = append(entries, d.serverRow(-2, sshProfile{Target: strings.TrimPrefix(endpoint, sshPrefix)}))
			if endpoint == s.endpoint {
				target = len(entries)
			}
		}
		add := row(0, fixed(func(g C) D {
			b := d.button("connection.ssh")
			if d.busy || s.mode != "" {
				g = g.Disabled()
			} else if b.Clicked(g) {
				d.editSSH(-1, sshProfile{Port: 22})
				d.invalidate()
			}
			style := material.Button(d.Theme, b, d.tr("＋ 添加服务器", "+ Add server"))
			style.Font = d.textFont(style.Font)
			style.Background = d.color("button.background", d.colors.shade(0xf6bd60, d.colors.Accent))
			style.Color = d.color("button.foreground", d.colors.shade(0x462e0b, d.colors.OnAccent))
			if b.Hovered() {
				style.Background = d.color("button.hoverBackground", style.Background)
			}
			style.TextSize, style.CornerRadius = 13, 7
			style.Inset = layout.Inset{Top: 7, Bottom: 7, Left: 11, Right: 11}
			return style.Layout(g)
		}))
		if s.mode == "edit" && s.index < 0 {
			add = d.sshForm()
		}
		entries = append(entries, add)
		if s.reveal {
			if s.mode == "edit" && s.index < 0 {
				target = len(entries)
			}
			list.ScrollTo(target)
			s.reveal = false
		}
		return d.themedList(list).Layout(g, len(entries)+1, func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			if i == 0 {
				return layout.Inset{Bottom: 18}.Layout(g, title)
			}
			content := inset(15, 13, entries[i-1])
			if i > 1 {
				content = col(0, fixed(inset(15, 0, d.rule)), fixed(content))
			}
			return layout.Background{}.Layout(g, func(g C) D {
				rect := clip.RRect{Rect: image.Rectangle{Max: g.Constraints.Min}}
				if i == 1 {
					rect.NW, rect.NE = g.Dp(11), g.Dp(11)
				}
				if i == len(entries) {
					rect.SW, rect.SE = g.Dp(11), g.Dp(11)
				}
				paint.FillShape(g.Ops, d.colors.Panel, rect.Op(g.Ops))
				return D{Size: g.Constraints.Min}
			}, content)
		})
	}}
}

func (d *Desktop) connectionLabel(endpoint string) string {
	if endpoint == "本机" {
		return d.tr("本机", "Local")
	}
	return endpoint
}

func (d *Desktop) serverRow(i int, p sshProfile) W {
	s := &d.ssh
	endpoint, detail, name := sshPrefix+p.address(), p.address(), p.Name
	if i == -1 {
		endpoint, detail = "本机", d.tr("本机内核", "Local core")
	}
	if i == -2 {
		name, detail = detail, d.tr("未保存", "Unsaved")
	} else if name == "" {
		name, detail = detail, d.tr("密码登录", "Password")
		if p.Auth == "key" {
			detail = d.tr("私钥登录", "Private key")
		}
	}
	if p.DeviceID != "" {
		detail += d.tr("  ·  自动登录", "  ·  Automatic sign-in")
	} else if p.Remember {
		detail += d.tr("  ·  凭据已加密保存", "  ·  Encrypted credential")
	}
	if p.SyncPlugins {
		detail += d.tr("  ·  自动同步插件", "  ·  Plugin sync on")
	}
	client := d.endpointClient(endpoint)
	current := client != nil && d.client == client
	status, tint := d.tr("未连接", "Offline"), d.colors.Muted
	expanded := s.mode != "" && s.index == i && (i >= 0 || s.interrupt != nil && s.interrupt == client)
	switch {
	case d.connecting && (expanded && s.mode == "dial" || i == -1 && s.mode != "dial"):
		status = d.activityLabel()
		if expanded && p.Fingerprint == "" {
			status = d.tr("正在获取主机指纹…", "Getting host fingerprint…")
		}
	case current:
		status, tint = d.tr("当前连接", "Current"), d.colors.Accent
	case client != nil:
		status, tint = d.tr("已连接（后台）", "Connected in background"), d.colors.Accent
	}
	summary := col(4, fixed(d.label(name, 14, d.colors.Text, true)), fixed(d.label(detail+"  ·  "+status, 12, tint, false)))
	if expanded {
		if s.mode == "dial" {
			return summary
		}
		return col(12, fixed(summary), fixed(d.sshForm()))
	}
	id := "connection." + strconv.Itoa(i)
	if i == -2 {
		id += ":" + endpoint
	}
	enabled := !d.busy && s.mode == ""
	confirm := func(mode string) {
		d.ssh = sshState{mode: mode, index: i, reveal: true, endpoint: endpoint, interrupt: client}
	}
	var actions []layout.FlexChild
	if i >= 0 {
		if p.Remember && p.Auth == "password" {
			actions = append(actions, fixed(d.action(id+".credential", d.tr("凭据", "Credential"), false, enabled, func() { d.openSSH(i) })))
		}
		actions = append(actions,
			fixed(d.action(id+".edit", d.tr("编辑", "Edit"), false, enabled, func() { d.editSSH(i, p) })),
			fixed(d.action(id+".remove", d.tr("移除", "Remove"), false, enabled, func() { d.ssh = sshState{mode: "remove", index: i, reveal: true} })),
		)
	}
	if client != nil {
		actions = append(actions, fixed(d.action(id+".disconnect", d.tr("断开", "Disconnect"), false, enabled, func() {
			if d.clientRunning(client) {
				confirm("disconnect")
				return
			}
			d.disconnect(client)
		})))
	}
	if client != nil && !current {
		actions = append(actions, fixed(d.action(id+".use", d.tr("使用", "Use"), true, enabled, func() {
			if d.activateEndpoint(endpoint) {
				d.connectionError = ""
				d.revealWorkspace()
			}
		})))
	} else if i != -2 {
		label := d.tr("连接", "Connect")
		if current {
			label = d.tr("重新连接", "Reconnect")
		}
		actions = append(actions, fixed(d.action(id+".connect", label, false, enabled, func() {
			if d.clientRunning(client) {
				confirm("reconnect")
				return
			}
			d.connectServer(i)
		})))
	}
	return func(g C) D {
		buttons := row(6, actions...)
		var content W
		switch {
		case len(actions) > 4 && g.Constraints.Max.X < g.Dp(420):
			content = col(7, fixed(summary), fixed(row(6, actions[:2]...)), fixed(row(6, actions[2:4]...)), fixed(row(6, actions[4:]...)))
		case g.Constraints.Max.X < g.Dp(350) && len(actions) > 2:
			content = col(7, fixed(summary), fixed(row(6, actions[:2]...)), fixed(row(6, actions[2:]...)))
		case g.Constraints.Max.X < g.Dp(460) || len(actions) > 4 && g.Constraints.Max.X < g.Dp(600):
			content = col(7, fixed(summary), fixed(buttons))
		default:
			content = row(10, grow(summary), fixed(buttons))
		}
		if i == -1 && d.connectionError != "" && s.mode == "" {
			content = col(7, fixed(content), fixed(d.label(d.connectionError, 13, d.colors.Danger, false)))
		}
		return content(g)
	}
}

func (d *Desktop) connectServer(i int) {
	if i < 0 {
		d.connect("")
	} else {
		d.connectSSH(i, false)
	}
}

func (d *Desktop) connectSSH(i int, confirmed bool) {
	d.openSSH(i)
	p := d.prefs.Servers[i]
	if d.ssh.mode == "auth" && p.Auth == "password" && p.Remember && d.ssh.remember.Value && (p.DeviceID != "" || d.passwords.store != nil) {
		d.dialSSH(confirmed)
	}
}

func (d *Desktop) sshForm() W {
	s := &d.ssh
	cancel := d.action("connection.cancel", d.tr("取消", "Cancel"), false, true, func() {
		d.cancelWorkspaceIntent()
		d.clearSSHSecrets()
		d.ssh = sshState{}
		d.connectionError = ""
	})
	controls := func(title string, fn func()) W {
		return row(7, fixed(d.action("connection.confirm."+s.mode, title, true, !d.busy, fn)), fixed(cancel))
	}
	var fields []layout.FlexChild
	switch s.mode {
	case "disconnect", "reconnect":
		label := d.tr("确认断开", "Disconnect")
		warning := d.tr("断开将中断这台主机所有工作区中正在运行的任务。", "Disconnecting will stop running tasks in all workspaces on this host.")
		if s.mode == "reconnect" {
			label = d.tr("确认重新连接", "Reconnect")
			warning = d.tr("重新连接将中断这台主机所有工作区中正在运行的任务。", "Reconnecting will stop running tasks in all workspaces on this host.")
		}
		fields = append(fields, fixed(d.label(warning, 13, d.colors.Danger, true)), fixed(controls(label, func() {
			client, index, mode := s.interrupt, s.index, s.mode
			d.ssh = sshState{}
			if mode == "disconnect" {
				d.disconnect(client)
			} else if index == -1 {
				d.startCore("本机", nil, sshCredentialRequest{}, true)
			} else {
				d.connectSSH(index, true)
			}
		})))
	case "edit":
		formField := func(name, hint string, e *widget.Editor) W {
			return col(4, fixed(d.sub(name)), fixed(d.field(e, hint)))
		}
		pair := func(a, b W) W {
			return func(g C) D {
				if g.Constraints.Max.X < g.Dp(370) {
					return col(9, fixed(a), fixed(b))(g)
				}
				return row(12, grow(a), grow(b))(g)
			}
		}
		option := func(id, label string, useKey bool) W {
			selected := useKey == s.useKey
			item := inset(16, 5, d.label(label, 13, d.colors.Text, selected))
			if selected {
				item = box(d.colors.Surface, 6, item)
			}
			return d.navButton("connection."+id, label, selected, item, func() {
				s.useKey, s.problem = useKey, ""
			})
		}
		methods := box(d.colors.Border, 8, inset(2, 2, row(0, fixed(option("password", d.tr("密码", "Password"), false)), fixed(option("key", d.tr("私钥", "Private key"), true)))))
		title := d.tr("编辑服务器", "Edit server")
		if s.index < 0 {
			title = d.tr("添加服务器", "Add server")
		}
		fields = append(fields, fixed(d.label(title, 15, d.colors.Text, true)),
			fixed(pair(formField(d.tr("名称（可选）", "Name (optional)"), d.tr("服务器别名", "Server alias"), &s.name), formField(d.tr("主机", "Host"), d.tr("主机名或 IPv4 地址", "Hostname or IPv4"), &s.host))),
			fixed(pair(formField(d.tr("用户", "User"), d.tr("登录用户名", "Username"), &s.user), formField(d.tr("端口", "Port"), "22", &s.port))),
			fixed(row(10, fixed(d.sub(d.tr("认证方式", "Sign in with"))), fixed(methods))))
		if s.useKey {
			if s.index >= 0 && d.prefs.Servers[s.index].Auth == "key" && d.prefs.Servers[s.index].Remember {
				fields = append(fields, fixed(d.sub(d.tr("已保存私钥。请在连接时更换凭据。", "Private key saved. Replace it when connecting."))))
			} else {
				fields = append(fields, fixed(formField(d.tr("私钥文件路径（也可连接时填写）", "Private key file (optional until login)"), d.tr("绝对路径或 ~/ 开头的路径", "Absolute path or ~/…"), &s.path)))
			}
		}
		fields = append(fields, fixed(func(g C) D {
			check := material.CheckBox(d.Theme, &s.syncPlugins, d.tr("连接时自动同步本机插件", "Sync local plugins on connect"))
			check.TextSize = 13
			check.Font = d.textFont(check.Font)
			return check.Layout(g)
		}))
		if s.syncPlugins.Value {
			fields = append(fields, fixed(d.sub(d.tr("仅上传兼容的插件包。新装沿用本机开关，升级保留服务器开关。配置和对话记录留在原机。", "Upload compatible packages only. New installs inherit local enablement. Updates keep server settings. Configuration and chats stay on their host."))))
		}
		fields = append(fields, fixed(controls(d.tr("保存", "Save"), d.saveSSH)))
	case "remove":
		fields = append(fields, fixed(d.sub(d.tr("确定移除这台服务器及已保存的指纹？已有连接会保留。", "Remove this server and its saved fingerprint? Existing connections will stay open."))), fixed(controls(d.tr("确认移除", "Remove"), func() {
			old := d.prefs.Servers[s.index]
			d.prefs.Servers = slices.Delete(d.prefs.Servers, s.index, s.index+1)
			if d.savePrefs() {
				d.retirePassword(old)
				d.ssh = sshState{}
				d.connectionError = ""
			}
		})))
	case "verify":
		fields = append(fields, fixed(d.sub(d.tr("首次连接，请与管理员核对主机指纹。确认后将在本机保存此指纹。", "First connection. Verify the host fingerprint with your administrator before trusting it. It will be saved locally."))), fixed(d.label(s.fingerprint, 13, d.colors.Text, true)), fixed(controls(d.tr("信任此指纹", "Trust fingerprint"), func() {
			p := &d.prefs.Servers[s.index]
			for i, other := range d.prefs.Servers {
				if strings.EqualFold(p.host(), other.host()) && p.sshPort() == other.sshPort() && other.Fingerprint == "" {
					d.prefs.Servers[i].Fingerprint = s.fingerprint
					d.prefs.Servers[i].Remember = false
					d.prefs.Servers[i].DeviceID = ""
					d.prefs.Servers[i].LegacyPassword = false
				}
			}
			if d.savePrefs() {
				d.openSSH(s.index)
			}
		})))
	case "blocked":
		fields = append(fields,
			fixed(d.label(d.tr("主机指纹已变化，已拒绝连接。请联系管理员核实。", "Host fingerprint changed. Connection blocked. Contact your administrator."), 13, d.colors.Danger, true)),
			fixed(d.sub(d.tr("原指纹  ", "Saved fingerprint  ")+d.prefs.Servers[s.index].Fingerprint)),
			fixed(d.sub(d.tr("新指纹  ", "New fingerprint  ")+s.fingerprint)),
			fixed(row(0, fixed(cancel))),
		)
	case "auth", "retry":
		if d.connectionError != "" {
			fields = append(fields, fixed(d.label(d.connectionError, 13, d.colors.Danger, false)))
		}
		if s.mode == "auth" {
			p := d.prefs.Servers[s.index]
			fields = append(fields, d.passwordFields(p)...)
		}
		if d.endpointClient(sshPrefix+d.prefs.Servers[s.index].address()) != nil {
			fields = append(fields, fixed(d.label(d.tr("重新连接成功后，这台主机所有工作区中正在运行的任务将中断。", "Once reconnected, running tasks in all workspaces on this host will stop."), 13, d.colors.Danger, true)),
				fixed(controls(d.tr("确认重新连接", "Reconnect"), func() { d.dialSSH(true) })))
		} else {
			fields = append(fields, fixed(controls(d.tr("连接", "Connect"), d.submitSSH)))
		}
	}
	if s.problem != "" {
		fields = append(fields, fixed(d.label(s.problem, 13, d.colors.Danger, false)))
	}
	return col(10, fields...)
}

// A command-line target opens its profile without contacting the host.
func (d *Desktop) connect(target string) {
	if d.busy {
		return
	}
	d.clearSSHSecrets()
	if target == "" {
		d.ssh = sshState{}
		d.startCore("本机", nil, sshCredentialRequest{}, false)
		return
	}
	d.show("apla.connection")
	if err := transport.ValidateTarget(target); err != nil {
		d.connectionError = d.tr("SSH 目标格式无效，请检查主机、用户和端口。", "Invalid SSH target. Check host, user and port.")
		return
	}
	addr, raw, hasPort := strings.Cut(target, ":")
	p := sshProfile{Target: addr, Port: 22}
	if hasPort {
		p.Port, _ = strconv.Atoi(raw)
	}
	for i, other := range d.prefs.Servers {
		if other.address() == p.address() {
			if other.Fingerprint != "" {
				d.openSSH(i)
			} else {
				d.ssh = sshState{mode: "retry", index: i, reveal: true}
				d.clearSSHSecrets()
			}
			return
		}
	}
	d.editSSH(-1, p)
}

// Only the UI thread adopts a candidate, after its first snapshot succeeds.
func (d *Desktop) startCore(endpoint string, cfg *transport.Config, q sshCredentialRequest, confirmed bool) {
	for _, w := range d.sessions {
		if w.endpoint == endpoint && w.hasPendingFiles("") {
			err := errors.New(d.tr("请先完成文件操作并保存修改，再重新连接：", "Before reconnecting, finish file operations and save changes in ") + w.path)
			d.connectionError = err.Error()
			d.sshFailed(err)
			return
		}
	}
	if !d.beginReconnect(endpoint, confirmed) {
		err := errors.New(d.tr("这台主机仍有任务正在运行，请确认中断任务后再重新连接。", "Tasks are still running on this host. Confirm that you want to stop them before reconnecting."))
		d.connectionError = err.Error()
		d.sshFailed(err)
		return
	}
	d.connectionError = ""
	d.busy, d.connecting = true, true
	d.progress = "正在连接…"
	if cfg != nil {
		// Each dial has a single producer. Only the latest stage needs a frame.
		progress := make(chan string, 1)
		d.sshProgress = progress
		cfg.Progress = func(message string) {
			if d.ctx.Err() != nil {
				return
			}
			select {
			case <-progress:
			default:
			}
			progress <- message
			d.invalidate()
		}
	}
	account := q.account
	store, device := d.passwords.database(), d.passwords.deviceBackend()
	if q.device {
		store = device
	}
	deletion := d.passwords.deleting[account]
	replacing := account != "" && d.prefs.Servers[d.ssh.index].Remember && !q.device && !q.move
	if account != "" && !replacing && (!q.read || q.move) {
		// New items are unreferenced until the UI adopts the connection. Never
		// overwrite an existing device item while another window might use it.
		pending := d.prefs.Servers[d.ssh.index]
		pending.Remember = true
		if q.device || q.move {
			pending.DeviceID = rand.Text()
			account = pending.passwordAccount()
		}
		d.passwords.saving = pending
	}
	// Resolve UI text before dialing so the worker never reads mutable preferences.
	failure := d.tr("连接 %s 失败，%w", "Could not connect to %s. %w")
	display := d.connectionLabel(endpoint)
	hiddenError := d.tr("远端 apla-core 返回错误，已隐藏包含敏感信息的详情。", "Remote apla-core error. Sensitive details hidden.")
	hiddenWarning := d.tr("远端 apla-core 返回警告，已隐藏包含敏感信息的详情。", "Remote apla-core warning. Sensitive details hidden.")
	messages := d.passwordMessages()
	cleanupWarning := d.passwordCleanupWarning()
	saveWarning := d.tr("已连接，但凭据未能保存到应用数据库。", "Connected, but could not save credentials in the app database.")
	if q.device || q.move {
		saveWarning = d.tr("已连接，但密码未能保存到本机系统凭据库。", "Connected, but could not save the password in the system credential store.")
	}
	removedWarning := d.tr("其他窗口已忘记凭据或移除服务器，本次未保留凭据。", "Another window removed the credential or server. The credential was not kept.")
	r := response{connecting: true, endpoint: endpoint, focusVersion: d.focusVersion}
	if cfg != nil {
		r.fingerprint = cfg.Fingerprint
	}
	if cfg != nil && d.prefs.Servers[d.ssh.index].SyncPlugins {
		r.pluginSync = &sshPluginSync{progressLabel: d.tr("正在同步本机插件 %s…", "Syncing local plugin %s…")}
	}
	go func() {
		var save []byte
		var write func([]byte) error
		if account != "" {
			if deletion != nil {
				select {
				case <-deletion.done:
				case <-d.ctx.Done():
					return
				}
			}
			if store.get == nil {
				unlocked, err := vault.Unlock(q.master, q.create)
				q.master = ""
				if err != nil {
					r.err = privateSSHError{cause: errUnlockSSH, message: messages.unlock}
				} else {
					store = sshVault{true, unlocked.Get, unlocked.PrepareWrite, unlocked.Delete}
					r.unlocked = &store
				}
			}
			if r.err == nil {
				save, r.err = q.prepare(cfg, store, messages)
				destination := store
				if q.move {
					destination = device
				}
				defer clear(save)
				if r.err == nil && len(save) > 0 {
					var err error
					write, err = destination.prepareWrite(account)
					if err != nil {
						write = nil
						r.passwordWarning = saveWarning
					}
				}
			}
		}
		if r.err == nil {
			r.client, r.snapshot, r.err = dialCore(d.ctx, cfg, hiddenError, hiddenWarning, r.pluginSync)
		}
		if r.err != nil {
			r.err = fmt.Errorf(failure, display, r.err)
		} else if write != nil {
			d.passwords.writeMu.Lock()
			if d.ctx.Err() != nil || write(save) != nil {
				r.passwordWarning = saveWarning
			} else if replacing {
				// Another window may have forgotten this account during the write.
				if removed, err := store.removeUnused(account); err != nil {
					r.passwordWarning = cleanupWarning
				} else if removed {
					r.passwordWarning = removedWarning
				}
			}
			d.passwords.writeMu.Unlock()
		}
		select {
		case d.done <- r:
			d.invalidate()
		case <-d.ctx.Done():
			if r.client != nil {
				r.client.Close()
			}
		}
	}()
}

// link.New and Yamux may close a failed stream themselves. Keep its SSH
// session available for diagnostics until the initial list has finished.
type initialSSHStream struct {
	io.ReadWriteCloser
	mu            sync.Mutex
	ready, closed bool
}

func (s *initialSSHStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.ready {
		return s.ReadWriteCloser.Close()
	}
	return nil
}

func (s *initialSSHStream) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready = true
	if s.closed {
		s.ReadWriteCloser.Close()
	}
}

// A remote list error is arbitrary text. Never display a reflected secret.
type privateSSHError struct {
	cause   error
	message string
}

func (e privateSSHError) Error() string { return e.message }
func (e privateSSHError) Unwrap() error { return e.cause }

func dialCore(ctx context.Context, cfg *transport.Config, hiddenError, hiddenWarning string, syncPlugins *sshPluginSync) (client *link.Client, snap *link.Snapshot, err error) {
	var conn io.ReadWriteCloser
	if cfg == nil {
		conn, err = transport.Start(ctx, "")
	} else {
		defer func() {
			secret := cfg.Password
			if cfg.KeyPath != "" || cfg.PrivateKey != nil {
				clear(cfg.PrivateKey)
				cfg.PrivateKey = nil
				secret = cfg.Passphrase
			}
			cfg.Password, cfg.Passphrase = "", ""
			if secret != "" && err != nil && strings.Contains(err.Error(), secret) {
				err = privateSSHError{cause: err, message: hiddenError}
			}
			if secret != "" && snap != nil && strings.Contains(snap.Warning, secret) {
				snap.Warning = hiddenWarning
			}
		}()
		conn, err = transport.StartSSH(ctx, *cfg)
	}
	if err != nil {
		return nil, nil, err
	}
	stream := conn
	var ssh *initialSSHStream
	if cfg != nil {
		ssh = &initialSSHStream{ReadWriteCloser: conn}
		stream = ssh
	}
	client, err = link.New(stream)
	if err == nil {
		if cfg != nil && cfg.Progress != nil {
			cfg.Progress("正在同步远端插件信息…")
		}
		snap, err = client.Update(ctx, link.Request{Op: "list"})
	}
	if ssh != nil {
		if err != nil {
			err = transport.DiagnoseSSH(conn, err)
		}
		ssh.release()
	}
	if err != nil {
		if client != nil {
			client.Close()
		}
		return nil, nil, err
	}
	if cfg != nil && syncPlugins != nil {
		snap = syncPlugins.run(ctx, client, snap, cfg.Progress)
	}
	return client, snap, nil
}
