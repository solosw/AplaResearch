package pages

import (
	"context"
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
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const sshPrefix = "SSH · "

// Only connection metadata belongs in desktop preferences.
type sshProfile struct {
	Name, Target, Auth, KeyPath, Fingerprint string
	Port                                     int
	Remember                                 bool `json:",omitempty"`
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
	interrupt                    *link.Client
	endpoint                     string
	mode                         string
	index                        int
	reveal                       bool
	name, host, user, port, path widget.Editor
	useKey                       bool
	secret                       *widget.Editor
	remember                     widget.Bool
	manual                       bool
	fingerprint, problem         string
}

func (d *Desktop) clearSSHSecrets() {
	if d.ssh.interrupt != nil {
		d.ssh = sshState{}
	}
	// SetText alone leaves previous text recoverable through the editor's undo stack.
	if old := d.ssh.secret; old != nil {
		*old = widget.Editor{}
	}
	d.ssh.secret = &widget.Editor{SingleLine: true, Mask: '•', InputHint: key.HintPassword}
}

func (d *Desktop) sshConnected(passwordWarning string) {
	d.clearSSHSecrets()
	d.connectionError = ""
	if passwordWarning == "" && d.ssh.mode == "dial" {
		i := d.ssh.index
		p := d.prefs.Servers[i]
		if p.passwordAccount() != "" && d.passwords.backend().available && p.Remember != d.ssh.remember.Value {
			d.setRemember(i, d.ssh.remember.Value)
		}
	}
	if passwordWarning == "" && d.passwords.saving.Remember {
		// The user may have removed the profile in another window while
		// the keychain prompt was open, or saving the opt-in may have failed.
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
		s.mode, s.manual = "auth", true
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
			s.problem = "请检查主机中的用户名与用户栏是否一致。"
			return
		}
		user, host = inline, rest
	}
	port := 22
	if raw := strings.TrimSpace(s.port.Text()); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 {
			s.problem = "端口范围为 1 到 65535。"
			return
		}
		port = int(n)
	}
	p := sshProfile{Name: strings.TrimSpace(s.name.Text()), Target: user + "@" + host, Port: port, Auth: "password"}
	if user == "" || strings.Contains(host, ":") || transport.ValidateTarget(p.address()) != nil {
		s.problem = "请输入主机名或 IPv4 地址和用户名，端口请单独填写。"
		return
	}
	if s.useKey {
		p.Auth, p.KeyPath = "key", strings.TrimSpace(s.path.Text())
		if !filepath.IsAbs(p.KeyPath) && !strings.HasPrefix(p.KeyPath, "~/") {
			s.problem = "请填写私钥文件的绝对路径或以 ~/ 开头的路径。"
			return
		}
	}
	if strings.Contains(p.Name, "PRIVATE KEY-----") || strings.Contains(p.KeyPath, "PRIVATE KEY-----") {
		s.problem = "请勿粘贴私钥内容。"
		return
	}
	for i, other := range d.prefs.Servers {
		if i != s.index && other.address() == p.address() {
			s.problem = "该用户和服务器已经保存。"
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
		p.Remember = old.Remember && p.passwordAccount() != "" && p.passwordAccount() == old.passwordAccount()
		d.prefs.Servers[s.index] = p
	}
	s.problem = ""
	if d.savePrefs() && s.mode == "edit" {
		d.retirePassword(old)
		d.ssh = sshState{}
		d.connectionError = ""
	} else if s.mode == "edit" && s.problem == "" {
		s.problem = "保存服务器失败，请检查本机配置后重试。"
	}
}

func (d *Desktop) openSSH(i int) {
	d.clearSSHSecrets()
	d.connectionError = ""
	p := d.prefs.Servers[i]
	d.ssh = sshState{mode: "auth", index: i, reveal: true, secret: d.ssh.secret}
	d.ssh.remember.Value = p.Remember && p.passwordAccount() != "" && d.passwords.backend().available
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
	var account string
	// First contact only obtains the host key. Credentials are entered after verification.
	if cfg.Fingerprint != "" {
		if p.Auth == "key" {
			cfg.KeyPath, cfg.Passphrase = p.KeyPath, s.secret.Text()
		} else {
			if s.remember.Value && d.passwords.backend().available {
				account = p.passwordAccount()
			}
			cfg.Password = s.secret.Text()
			if cfg.Password == "" && (account == "" || !p.Remember || s.manual) {
				s.problem = "请输入登录密码。"
				return
			}
		}
	}
	s.mode, s.problem = "dial", ""
	d.clearSSHSecrets()
	d.startCore(sshPrefix+p.address(), &cfg, account, confirmed)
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
		title := col(7, fixed(d.label("SSH 服务器", 22, ink, true)), fixed(d.sub("首次连接 Linux 服务器时自动部署 apla-core，每次连接都会同步远端插件信息。切换主机会保留其他连接和工作区。")))
		entries := []W{d.serverRow(-1, sshProfile{Name: "本机"})}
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
			style := material.Button(d.Theme, b, "＋ 添加服务器")
			style.Background, style.Color, style.TextSize, style.CornerRadius = rgb(0xf6bd60), rgb(0x462e0b), 13, 7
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
		return material.List(d.Theme, list).Layout(g, len(entries)+1, func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			if i == 0 {
				return layout.Inset{Bottom: 18}.Layout(g, title)
			}
			content := inset(15, 13, entries[i-1])
			if i > 1 {
				content = col(0, fixed(inset(15, 0, rule)), fixed(content))
			}
			return layout.Background{}.Layout(g, func(g C) D {
				rect := clip.RRect{Rect: image.Rectangle{Max: g.Constraints.Min}}
				if i == 1 {
					rect.NW, rect.NE = g.Dp(11), g.Dp(11)
				}
				if i == len(entries) {
					rect.SW, rect.SE = g.Dp(11), g.Dp(11)
				}
				paint.FillShape(g.Ops, paper, rect.Op(g.Ops))
				return D{Size: g.Constraints.Min}
			}, content)
		})
	}}
}

func (d *Desktop) serverRow(i int, p sshProfile) W {
	s := &d.ssh
	endpoint, detail, name := sshPrefix+p.address(), p.address(), p.Name
	if i == -1 {
		endpoint, detail = "本机", "本机内核"
	}
	if i == -2 {
		name, detail = detail, "未保存"
	} else if name == "" {
		name, detail = detail, "密码登录"
		if p.Auth == "key" {
			detail = "私钥登录"
		}
	}
	client := d.endpointClient(endpoint)
	current := client != nil && d.client == client
	status, tint := "未连接", quiet
	expanded := s.mode != "" && s.index == i && (i >= 0 || s.interrupt != nil && s.interrupt == client)
	switch {
	case d.connecting && (expanded && s.mode == "dial" || i == -1 && s.mode != "dial"):
		status = d.progress
		if expanded && p.Fingerprint == "" {
			status = "正在获取主机指纹…"
		}
	case current:
		status, tint = "当前连接", teal
	case client != nil:
		status, tint = "已连接（后台）", teal
	}
	summary := col(4, fixed(d.label(name, 14, ink, true)), fixed(d.label(detail+"  ·  "+status, 12, tint, false)))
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
		actions = append(actions,
			fixed(d.action(id+".edit", "编辑", false, enabled, func() { d.editSSH(i, p) })),
			fixed(d.action(id+".remove", "移除", false, enabled, func() { d.ssh = sshState{mode: "remove", index: i, reveal: true} })),
		)
	}
	if client != nil {
		actions = append(actions, fixed(d.action(id+".disconnect", "断开", false, enabled, func() {
			if d.clientRunning(client) {
				confirm("disconnect")
				return
			}
			go client.Close()
		})))
	}
	if client != nil && !current {
		actions = append(actions, fixed(d.action(id+".use", "使用", true, enabled, func() {
			if d.activateEndpoint(endpoint) {
				d.connectionError = ""
				d.revealWorkspace()
			}
		})))
	} else if i != -2 {
		label := "连接"
		if current {
			label = "重新连接"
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
		case g.Constraints.Max.X < g.Dp(280) && len(actions) > 2:
			content = col(7, fixed(summary), fixed(row(6, actions[:2]...)), fixed(row(6, actions[2:]...)))
		case g.Constraints.Max.X < g.Dp(460):
			content = col(7, fixed(summary), fixed(buttons))
		default:
			content = row(10, grow(summary), fixed(buttons))
		}
		if i == -1 && d.connectionError != "" && s.mode == "" {
			content = col(7, fixed(content), fixed(d.label(d.connectionError, 13, rust, false)))
		}
		return content(g)
	}
}

func (d *Desktop) connectServer(i int) {
	if i < 0 {
		d.connect("")
	} else {
		d.openSSH(i)
	}
}

func (d *Desktop) sshForm() W {
	s := &d.ssh
	cancel := d.action("connection.cancel", "取消", false, true, func() {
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
		label := "断开"
		if s.mode == "reconnect" {
			label = "重新连接"
		}
		fields = append(fields, fixed(d.label(label+"将中断这台主机所有工作区中正在运行的任务。", 13, rust, true)), fixed(controls("确认"+label, func() {
			client, index, mode := s.interrupt, s.index, s.mode
			d.ssh = sshState{}
			if mode == "disconnect" {
				go client.Close()
			} else if index == -1 {
				d.startCore("本机", nil, "", true)
			} else {
				d.openSSH(index)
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
			item := inset(16, 5, d.label(label, 13, ink, selected))
			if selected {
				item = box(white, 6, item)
			}
			return d.navButton("connection."+id, label, selected, item, func() {
				s.useKey, s.problem = useKey, ""
			})
		}
		methods := box(line, 8, inset(2, 2, row(0, fixed(option("password", "密码", false)), fixed(option("key", "私钥", true)))))
		title := "编辑服务器"
		if s.index < 0 {
			title = "添加服务器"
		}
		fields = append(fields, fixed(d.label(title, 15, ink, true)),
			fixed(pair(formField("名称（可选）", "服务器别名", &s.name), formField("主机", "主机名或 IPv4 地址", &s.host))),
			fixed(pair(formField("用户", "登录用户名", &s.user), formField("端口", "22", &s.port))),
			fixed(row(10, fixed(d.sub("认证方式")), fixed(methods))))
		if s.useKey {
			fields = append(fields, fixed(formField("私钥文件路径", "绝对路径或 ~/ 开头的路径", &s.path)))
		}
		fields = append(fields, fixed(controls("保存", d.saveSSH)))
	case "remove":
		fields = append(fields, fixed(d.sub("确定移除这台服务器及已保存的指纹？已有连接会保留。")), fixed(controls("确认移除", func() {
			old := d.prefs.Servers[s.index]
			d.prefs.Servers = slices.Delete(d.prefs.Servers, s.index, s.index+1)
			if d.savePrefs() {
				d.retirePassword(old)
				d.ssh = sshState{}
				d.connectionError = ""
			}
		})))
	case "verify":
		fields = append(fields, fixed(d.sub("首次连接，请与管理员核对主机指纹。确认后将在本机保存此指纹。")), fixed(d.label(s.fingerprint, 13, ink, true)), fixed(controls("信任此指纹", func() {
			p := &d.prefs.Servers[s.index]
			for i, other := range d.prefs.Servers {
				if strings.EqualFold(p.host(), other.host()) && p.sshPort() == other.sshPort() && other.Fingerprint == "" {
					d.prefs.Servers[i].Fingerprint = s.fingerprint
					d.prefs.Servers[i].Remember = false
				}
			}
			if d.savePrefs() {
				d.openSSH(s.index)
			}
		})))
	case "blocked":
		fields = append(fields,
			fixed(d.label("主机指纹已变化，已拒绝连接。请联系管理员核实。", 13, rust, true)),
			fixed(d.sub("原指纹  "+d.prefs.Servers[s.index].Fingerprint)),
			fixed(d.sub("新指纹  "+s.fingerprint)),
			fixed(row(0, fixed(cancel))),
		)
	case "auth", "retry":
		if d.connectionError != "" {
			fields = append(fields, fixed(d.label(d.connectionError, 13, rust, false)))
		}
		if s.mode == "auth" {
			p := d.prefs.Servers[s.index]
			if p.Auth == "key" {
				fields = append(fields, fixed(d.sub("私钥文件  "+p.KeyPath)), fixed(d.field(s.secret, "私钥口令（可选，仅本次使用）")))
			} else {
				fields = append(fields, d.passwordFields(p)...)
			}
		}
		if d.endpointClient(sshPrefix+d.prefs.Servers[s.index].address()) != nil {
			fields = append(fields, fixed(d.label("重新连接成功后，这台主机所有工作区中正在运行的任务将中断。", 13, rust, true)),
				fixed(controls("确认重新连接", func() { d.dialSSH(true) })))
		} else {
			fields = append(fields, fixed(controls("连接", d.submitSSH)))
		}
	}
	if s.problem != "" {
		fields = append(fields, fixed(d.label(s.problem, 13, rust, false)))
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
		d.startCore("本机", nil, "", false)
		return
	}
	d.show("apla.connection")
	if err := transport.ValidateTarget(target); err != nil {
		d.connectionError = "SSH 目标格式无效，请检查主机、用户和端口。"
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
func (d *Desktop) startCore(endpoint string, cfg *transport.Config, account string, confirmed bool) {
	if !d.beginReconnect(endpoint, confirmed) {
		err := errors.New("这台主机仍有任务正在运行，请确认中断任务后再重新连接。")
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
	store := d.passwords.backend()
	deletion := d.passwords.deleting[account]
	replacing := account != "" && d.prefs.Servers[d.ssh.index].Remember
	if account != "" && cfg.Password != "" && !replacing {
		// New opt-ins cannot be checked until the UI commits the preference.
		d.passwords.saving = d.prefs.Servers[d.ssh.index]
		d.passwords.saving.Remember = true
	}
	r := response{connecting: true, endpoint: endpoint, focusVersion: d.focusVersion}
	go func() {
		var save string
		if account != "" {
			if deletion != nil {
				select {
				case <-deletion.done:
				case <-d.ctx.Done():
					return
				}
			}
			if cfg.Password == "" {
				cfg.Password, r.err = store.read(account)
			} else {
				save = cfg.Password
			}
		}
		if r.err == nil {
			r.client, r.snapshot, r.err = dialCore(d.ctx, cfg)
		}
		if r.err != nil {
			r.err = fmt.Errorf("连接 %s 失败，%w", endpoint, r.err)
		} else if save != "" && d.ctx.Err() == nil {
			if store.put(account, save) != nil {
				r.passwordWarning = "已连接，但密码未能保存到 macOS 钥匙串。请在下次连接时重新输入。"
			} else if replacing {
				// Another window may have forgotten this account during Put.
				if removed, err := store.removeUnused(account); err != nil {
					r.passwordWarning = passwordCleanupWarning
				} else if removed {
					r.passwordWarning = "其他窗口已取消记住密码或移除服务器，本次未保留密码。"
				}
			}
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
type privateSSHError struct{ cause error }

func (e privateSSHError) Error() string {
	return "远端 apla-core 返回错误，已隐藏包含敏感信息的详情。"
}
func (e privateSSHError) Unwrap() error { return e.cause }

func dialCore(ctx context.Context, cfg *transport.Config) (client *link.Client, snap *link.Snapshot, err error) {
	var conn io.ReadWriteCloser
	if cfg == nil {
		conn, err = transport.Start(ctx, "")
	} else {
		defer func() {
			secret := cfg.Password
			if cfg.KeyPath != "" {
				secret = cfg.Passphrase
			}
			cfg.Password, cfg.Passphrase = "", ""
			if secret != "" && err != nil && strings.Contains(err.Error(), secret) {
				err = privateSSHError{err}
			}
			if secret != "" && snap != nil && strings.Contains(snap.Warning, secret) {
				snap.Warning = "远端 apla-core 返回警告，已隐藏包含敏感信息的详情。"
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
	return client, snap, nil
}
