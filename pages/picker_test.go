package pages

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/transport"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestWorkspaceTargets(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	old, remote := desktopCore(t), desktopCore(t)
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.starting = false
	d.setClient(old)
	d.apply(&link.Snapshot{Workspace: "old"})
	d.prefs.Servers = []sshProfile{{Name: strings.Repeat("实验室", 50), Target: "alice@lab", Port: 2200, Fingerprint: "saved"}}
	const endpoint = sshPrefix + "alice@lab:2200"
	const target = "layout:workspace:target:" + endpoint
	var ops op.Ops
	frame := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))})
	}
	click := func(id string) {
		t.Helper()
		frame()
		if d.buttons[id] == nil {
			t.Fatalf("missing %s", id)
		}
		d.buttons[id].Click()
		frame()
	}
	d.prefs.HideCenter = true
	click("layout:open-remote")
	frame()
	if d.prefs.HideCenter || d.picker.targets == nil || d.picker.targets.Position.Count != 2 || d.busy || d.settings || d.client != old {
		t.Fatal("opening the host list should reveal the center without switching sessions")
	}
	click("workspace:cancel")
	if d.picker.targets != nil || d.workspace != "old" {
		t.Fatal("cancel changed workspace or left the host list open")
	}
	click("workspace:remote")
	click("workspace:servers")
	if !d.settings || d.section != "apla.connection" || d.busy || d.ssh.mode != "" {
		t.Fatal("server management started a connection")
	}
	d.show("apla.workspace")
	click("workspace:remote")
	click(target)
	if d.ssh.mode != "auth" || d.ssh.index != 0 || d.section != "apla.connection" || d.busy || d.client != old || d.picker.client != nil {
		t.Fatal("saved target did not go through SSH authentication")
	}
	d.ssh.mode = "dial"
	d.complete(response{connecting: true, endpoint: endpoint, err: errors.New("authentication failed")})
	if d.intent.endpoint != endpoint || d.ssh.mode != "auth" || d.connectionError == "" {
		t.Fatal("retryable authentication failure lost the folder request or error")
	}
	click("connection.cancel")
	if d.intent.endpoint != "" {
		t.Fatal("canceling authentication retained the pending folder request")
	}
	d.show("apla.workspace")
	click("workspace:remote")
	click(target)
	// Simulate first contact and a new snapshot without opening any SSH connection.
	d.ssh.mode = "dial"
	d.prefs.Servers[0].Fingerprint = ""
	d.complete(response{connecting: true, endpoint: endpoint, err: &transport.HostKeyError{Fingerprint: "new"}})
	if d.ssh.mode != "verify" || d.intent.endpoint != endpoint || d.picker.client != nil {
		t.Fatal("first-use verification lost the request or opened prematurely")
	}
	click("connection.confirm.verify")
	if d.ssh.mode != "auth" || d.busy {
		t.Fatal("verification should lead to authentication")
	}
	d.ssh.mode = "dial"
	d.complete(response{connecting: true, endpoint: endpoint, err: errors.New("authentication failed")})
	if d.intent.endpoint != endpoint || d.ssh.mode != "auth" || d.picker.client != nil || d.client != old || d.workspace != "old" {
		t.Fatal("failed authentication changed the active workspace or lost the folder request")
	}
	d.ssh.mode = "dial"
	d.complete(response{connecting: true, client: remote, endpoint: endpoint, snapshot: &link.Snapshot{Workspace: "remote"}})
	deadline := time.After(5 * time.Second)
	for d.picker.pending != nil {
		select {
		case <-wake:
			d.processPicker()
		case <-deadline:
			t.Fatal("remote browser timed out")
		}
	}
	if d.settings || d.picker.client != remote || d.picker.dir.Path != home || d.workspace != "remote" || d.intent.endpoint != "" {
		t.Fatalf("connection did not open the new host's browser, got %q (%s)", d.picker.dir.Path, d.picker.problem)
	}
	click("picker:cancel")
	click("workspace:remote")
	click(target)
	if d.settings || d.busy || d.picker.client != remote {
		t.Fatal("selecting the connected host should browse directly")
	}
	click("picker:cancel")
	d.prefs.Servers = nil
	click("workspace:remote")
	frame()
	if d.picker.targets == nil || d.picker.targets.Position.Count != 3 {
		t.Fatal("expected local, active unlisted SSH and add-server hint")
	}
	click(target)
	if d.settings || d.picker.client != remote {
		t.Fatal("removing a saved profile hid the active SSH session")
	}
	click("picker:cancel")
	click("workspace:remote")
	original := nativeFolder
	defer func() { nativeFolder = original }()
	opened := make(chan struct{})
	nativeFolder = func(context.Context) (string, error) { close(opened); return "", nil }
	click("layout:workspace:target:本机")
	if d.connecting || d.intent.endpoint != "" || d.settings || d.picker.client != old || d.workspace != "old" {
		t.Fatal("local selection should reuse the original core and workspace")
	}
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("switching to local did not invoke native folder selection")
	}
	d.clearPicker()
	other := desktopCore(t)
	const second = sshPrefix + "alice@other"
	d.complete(response{connecting: true, client: other, endpoint: second, snapshot: &link.Snapshot{Workspace: "other"}})
	d.prefs.Servers = []sshProfile{{Target: "alice@other", Fingerprint: "saved"}}
	click("workspace:remote")
	frame()
	if d.picker.targets == nil || d.picker.targets.Position.Count != 3 {
		t.Fatal("expected local, saved SSH and unlisted background SSH exactly once")
	}
	click(target)
	if d.settings || d.busy || d.picker.client != remote || d.workspace != "remote" {
		t.Fatal("selecting the unlisted background host should reuse its workspace")
	}
	click("picker:cancel")
	click("workspace:remote")
	click("layout:workspace:target:" + second)
	if d.settings || d.busy || d.ssh.mode != "" || d.picker.client != other || d.workspace != "other" {
		t.Fatal("selecting a saved connected host should not prompt for authentication")
	}
}

func TestWorkspaceIntentInvalidation(t *testing.T) {
	setTestHome(t, t.TempDir())
	for _, reason := range []string{"failure", "page", "other host", "other form", "blocked", "canceled"} {
		t.Run(reason, func(t *testing.T) {
			d := newDesktop(t.Context(), func() {})
			defer d.Close()
			d.prefs.Servers = []sshProfile{{Target: "alice@lab", Fingerprint: "saved"}}
			endpoint := sshPrefix + "alice@lab"
			d.chooseWorkspaceTarget()
			d.selectWorkspaceTarget(endpoint, 0)
			switch reason {
			case "failure":
				d.ssh.mode = "dial"
				d.prefs.Servers[0].Fingerprint = ""
				d.complete(response{connecting: true, endpoint: endpoint, err: errors.New("connection failed")})
			case "other form":
				d.prefs.Servers = append(d.prefs.Servers, sshProfile{Target: "alice@other", Fingerprint: "other"})
				d.openSSH(1)
				d.ssh.mode = "dial"
				d.complete(response{connecting: true, endpoint: endpoint, err: errors.New("authentication failed")})
			case "blocked":
				d.ssh.mode = "dial"
				d.complete(response{connecting: true, endpoint: endpoint, err: &transport.HostKeyError{Changed: true, Fingerprint: "changed"}})
			case "canceled":
				d.ssh.mode = "dial"
				d.complete(response{connecting: true, endpoint: endpoint, err: context.Canceled})
			case "page":
				d.ssh.mode = "dial"
				d.complete(response{connecting: true, endpoint: endpoint, err: errors.New("authentication failed")})
				d.show("apla.plugins")
				d.show("apla.connection")
			case "other host":
				endpoint = sshPrefix + "alice@other"
			}
			d.complete(response{connecting: true, client: desktopCore(t), endpoint: endpoint, snapshot: &link.Snapshot{}})
			if !d.settings || d.picker.client != nil || d.intent.endpoint != "" {
				t.Fatal("stale request opened a folder browser or remained pending")
			}
		})
	}
}

func TestFolderPicker(t *testing.T) {
	home := t.TempDir()
	desktop := filepath.Join(home, "Desktop")
	project := filepath.Join(desktop, "项目 1")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	setTestHome(t, home)
	remote := desktopCore(t)
	setTestHome(t, t.TempDir())
	wake := make(chan struct{}, 16)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.endpoint = sshPrefix + "example"
	d.setClient(remote)
	d.Refresh()
	completeOperation(t, d)
	if d.workspace != desktop {
		t.Fatalf("initial workspace %q", d.workspace)
	}

	old := nativeFolder
	defer func() { nativeFolder = old }()
	nativeFolder = func(context.Context) (string, error) { t.Error("native picker opened for SSH"); return "", nil }
	wait := func() {
		t.Helper()
		deadline := time.After(4 * time.Second)
		for d.picker.pending != nil {
			select {
			case <-wake:
				d.processPicker()
			case <-deadline:
				t.Fatal("picker timed out")
			}
		}
	}
	var ops op.Ops
	frame := func() {
		t.Helper()
		size := image.Pt(382, 422)
		ops.Reset()
		g := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		if got := d.page("apla.workspace").Draw(g, d); got.Size != size {
			t.Fatalf("picker size %v", got.Size)
		}
	}
	click := func(key string) {
		t.Helper()
		if d.buttons[key] == nil {
			t.Fatalf("missing control %s", key)
		}
		d.buttons[key].Click()
		frame()
		wait()
		frame()
	}
	frame()
	d.prefs.HideCenter = true
	click("workspace:open")
	if d.prefs.HideCenter {
		t.Fatal("opening a folder left the center pane hidden")
	}
	if d.picker.dir.Path != desktop || d.picker.problem != "" {
		t.Fatalf("browse %q %s", d.picker.dir.Path, d.picker.problem)
	}
	click("layout:picker:folder:" + project)
	if d.picker.dir.Path != project || d.workspace != desktop {
		t.Fatal("merely browsing changed workspace")
	}
	click("picker:parent")
	if d.picker.dir.Path != desktop {
		t.Fatal("incorrect parent directory")
	}
	d.browseFolder(filepath.Join(desktop, "missing"))
	wait()
	frame()
	if d.picker.problem == "" || d.picker.dir.Path != desktop {
		t.Fatal("failed browse lost selection")
	}
	d.picker.problem = strings.Repeat("很长的目录名/", 200)
	frame()
	if d.picker.list.Position.Count == 0 {
		t.Fatal("a long error pushed all folders out of view")
	}
	click("picker:home")
	if d.picker.dir.Path != home || d.picker.problem != "" {
		t.Fatal("incorrect host home")
	}
	click("picker:cancel")
	if d.picker.client != nil || d.workspace != desktop {
		t.Fatal("remote cancel changed workspace")
	}
	click("workspace:open")
	click("layout:picker:folder:" + project)
	click("picker:open")
	completeOperation(t, d)
	if d.workspace != project {
		t.Fatalf("opened %q instead of %q", d.workspace, project)
	}

	frame()
	click("workspace:open")
	retryPath := filepath.Join(desktop, "新目录")
	d.browseFolder(retryPath)
	wait()
	frame()
	if d.picker.problem == "" {
		t.Fatal("missing directory was not reported")
	}
	if err := os.Mkdir(retryPath, 0700); err != nil {
		t.Fatal(err)
	}
	click("picker:retry")
	if d.picker.dir.Path != retryPath || d.picker.problem != "" {
		t.Fatal("retry did not reopen the requested directory")
	}
	click("picker:cancel")
	if d.picker.client != nil || d.workspace != project {
		t.Fatal("cancel submitted a remote directory")
	}

	click("workspace:open")
	click("layout:picker:folder:" + project)
	click("picker:new")
	d.picker.name.SetText("../invalid")
	click("picker:create")
	if d.busy || d.picker.client != remote || d.picker.dir.Path != project {
		t.Fatal("invalid name left the parent picker")
	}
	d.picker.name.SetText("新项目")
	click("picker:parent")
	if d.picker.name.Text() != "新项目" {
		t.Fatal("changing the parent discarded the name")
	}
	d.picker.name.SetText(filepath.Base(project))
	click("picker:create")
	if d.busy || d.picker.createProblem == "" || d.picker.name.Text() != filepath.Base(project) || d.workspace != project {
		t.Fatal("an existing directory was opened or the error was lost")
	}
	d.picker.name.SetText("新项目")
	click("picker:create")
	completeOperation(t, d)
	created := filepath.Join(desktop, "新项目")
	if d.workspace != created || d.picker.client != nil || d.sessionFor(remote, project) == nil {
		t.Fatal("remote workspace was not opened alongside the old one", d.workspace)
	}
	if info, err := os.Stat(created); err != nil || !info.IsDir() {
		t.Fatal(info, err)
	}

	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: project, OpenWorkspaces: []string{project}})
	nativeFolder = func(context.Context) (string, error) { return "", nil }
	d.show("apla.workspace")
	d.pickFolder()
	wait()
	if d.busy || d.workspace != project || d.picker.client != nil {
		t.Fatal("native cancel changed workspace")
	}
	nativeFolder = func(context.Context) (string, error) { return desktop, nil }
	d.pickFolder()
	wait()
	completeOperation(t, d)
	if d.workspace != desktop {
		t.Fatal("native selection was not applied")
	}
	d.prefs.Language = "en"
	frame()
	click("workspace:create")
	localParent := d.picker.dir.Path
	d.picker.name.SetText("Cancelled")
	click("picker:cancel")
	if _, err := os.Stat(filepath.Join(localParent, "Cancelled")); !os.IsNotExist(err) || d.workspace != desktop {
		t.Fatal("cancel created or opened a local workspace")
	}
	click("workspace:create")
	d.picker.address.SetText(desktop)
	click("picker:go")
	d.picker.name.SetText("Local project")
	click("picker:create")
	completeOperation(t, d)
	if d.workspace != filepath.Join(desktop, "Local project") || d.client == remote || d.picker.client != nil {
		t.Fatal("local workspace not opened on the selected core", d.workspace)
	}
	for _, reason := range []string{"settings", "switch client"} {
		d.show("apla.workspace")
		started := make(chan struct{})
		canceled := make(chan struct{})
		nativeFolder = func(ctx context.Context) (string, error) {
			close(started)
			<-ctx.Done()
			close(canceled)
			return project, nil
		}
		d.pickFolder()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("picker did not launch")
		}
		if reason == "settings" {
			d.show("apla.plugins")
			d.processPicker()
		} else {
			d.setClient(desktopCore(t))
		}
		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatal("old picker was not canceled")
		}
		d.processPicker()
		if d.busy || d.picker.client != nil {
			t.Fatalf("old selection leaked after %s", reason)
		}
	}
}
