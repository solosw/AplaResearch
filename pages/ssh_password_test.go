package pages

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/store"
	"aplaresearch/internal/vault"
	"gioui.org/io/input"
	"golang.org/x/crypto/ssh"
)

type memoryPasswords struct {
	items                        map[string]string
	reads, writes, removes       int
	readErr, writeErr, removeErr error
}

func (m *memoryPasswords) get(account string) ([]byte, error) {
	m.reads++
	return []byte(m.items[account]), m.readErr
}

func (m *memoryPasswords) prepareWrite(account string) (func([]byte) error, error) {
	return func(value []byte) error { return m.put(account, string(value)) }, nil
}

func (m *memoryPasswords) put(account, password string) error {
	m.writes++
	if m.writeErr == nil {
		m.items[account] = password
	}
	return m.writeErr
}

func (m *memoryPasswords) remove(account string) error {
	m.removes++
	if m.removeErr == nil {
		delete(m.items, account)
	}
	return m.removeErr
}

func passwordDesktop(t *testing.T, p sshProfile) (*Desktop, *memoryPasswords, func(string)) {
	t.Helper()
	connectionHome(t)
	d := newDesktop(t.Context(), func() {})
	d.sshCoreDir = fixtureCoreDir(t)
	t.Cleanup(d.Close)
	m := &memoryPasswords{items: make(map[string]string)}
	d.passwords.store = &sshVault{true, m.get, m.prepareWrite, m.remove}
	d.passwords.device = &sshVault{}
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("could not save fixture profile")
	}
	d.show("apla.connection")
	return d, m, connectionUI(t, d, new(input.Router))
}

func checkPasswordPrivacy(t *testing.T, d *Desktop) {
	t.Helper()
	data, err := storedPrefs(filepath.Join(os.Getenv("HOME"), "AplaResearch", "Config"))
	if err != nil {
		t.Fatal("cannot read fixture preferences")
	}
	text := data + d.connectionError + d.warning + d.ssh.problem
	for _, n := range d.notices.history {
		text += n.message
	}
	if strings.Contains(text, fixturePassword) || strings.Contains(text, replacementPassword) {
		t.Fatal("credential appeared in preferences or messages")
	}
}

func finishPasswordDeletion(t *testing.T, d *Desktop, p sshProfile) {
	t.Helper()
	job := d.passwords.deleting[p.passwordAccount()]
	if job == nil {
		t.Fatal("missing password deletion")
	}
	select {
	case <-job.done:
		d.pollSSHPasswords()
	case <-time.After(3 * time.Second):
		t.Fatal("password deletion did not finish")
	}
}

func TestSSHDatabaseCredential(t *testing.T) {
	const master = "master password for isolated test"
	const phrase = "fixture key passphrase"
	for _, kind := range []string{"password", "key", "legacy"} {
		t.Run(kind, func(t *testing.T) {
			home := connectionHome(t)
			newWindow := func() (*Desktop, func(string)) {
				d := newDesktop(t.Context(), func() {})
				d.sshCoreDir = fixtureCoreDir(t)
				d.passwords.device = &sshVault{}
				t.Cleanup(d.Close)
				d.show("apla.connection")
				return d, connectionUI(t, d, new(input.Router))
			}
			d, click := newWindow()
			var p sshProfile
			if kind == "key" {
				_, secret, err := ed25519.GenerateKey(nil)
				if err != nil {
					t.Fatal(err)
				}
				key, err := ssh.MarshalPrivateKeyWithPassphrase(secret, "fixture", []byte(phrase))
				if err != nil {
					t.Fatal(err)
				}
				public, err := ssh.NewPublicKey(secret.Public())
				if err != nil {
					t.Fatal(err)
				}
				p = connectionServerAuth(t, func(int) string { return "" }, serveFixtureCore, public)
				p.Auth, p.KeyPath = "key", filepath.Join(home, "fixture-key")
				if err := os.WriteFile(p.KeyPath, pem.EncodeToMemory(key), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				p = connectionServer(t, func(int) string { return "" })
			}
			var imports atomic.Int32
			if kind == "legacy" {
				if err := json.Unmarshal([]byte(`{"Remember":true}`), &p); err != nil || !p.LegacyPassword || p.Remember {
					t.Fatal("old remember flag is not isolated")
				}
				d.passwords.legacyGet = func(account string) (string, error) {
					imports.Add(1)
					if account != p.passwordAccount() {
						return "", vault.ErrNotFound
					}
					return fixturePassword, nil
				}
			}
			d.prefs.Servers = []sshProfile{p}
			if !d.savePrefs() {
				t.Fatal("save profile")
			}
			click("0.connect")
			if d.ssh.remember.Value || !d.ssh.createVault || d.ssh.master.Mask == 0 || d.ssh.repeat.Mask == 0 {
				t.Fatal("invalid initial state")
			}
			if kind == "legacy" {
				click("import")
			} else {
				d.ssh.remember.Value = true
				if kind == "key" {
					d.ssh.secret.Insert(phrase)
				} else {
					d.ssh.secret.Insert(fixturePassword)
				}
			}
			a, b := d.ssh.master, d.ssh.repeat
			a.Insert(master)
			click("confirm")
			if d.busy || d.ssh.problem == "" || imports.Load() != 0 {
				t.Fatal("accepted unconfirmed master password")
			}
			b.Insert(master)
			click("confirm")
			completeOperation(t, d)
			if d.client == nil || d.passwords.store == nil || !d.prefs.Servers[0].Remember || d.prefs.Servers[0].LegacyPassword || d.prefs.Servers[0].KeyPath != "" || a.Text() != "" || b.Text() != "" {
				t.Fatal("credential not imported or fields not cleared", d.connectionError)
			}
			if kind == "legacy" && imports.Load() != 1 {
				t.Fatal("expected exactly one Keychain import")
			}
			if kind == "key" {
				if err := os.Remove(p.KeyPath); err != nil {
					t.Fatal(err)
				}
			}
			checkPasswordPrivacy(t, d)
			data, err := os.ReadFile(filepath.Join(home, "AplaResearch", "Config", "state.vscdb"))
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{master, phrase, fixturePassword, "BEGIN OPENSSH PRIVATE KEY"} {
				if bytes.Contains(data, []byte(text)) {
					t.Fatal("plaintext credential leaked to SQLite")
				}
			}
			other, press := newWindow()
			press("0.connect")
			if !other.ssh.remember.Value || other.ssh.createVault || other.passwords.store != nil {
				t.Fatal("window did not start locked")
			}
			other.ssh.master.Insert("incorrect")
			press("confirm")
			completeOperation(t, other)
			if other.client != nil || other.passwords.store != nil || other.ssh.manual || other.ssh.master.Text() != "" || other.connectionError == "" {
				t.Fatal("incorrect master password was not rejected cleanly")
			}
			other.ssh.master.Insert(master)
			press("confirm")
			completeOperation(t, other)
			if other.client == nil || other.connectionError != "" {
				t.Fatal("database login failed", other.connectionError)
			}
			press("0.connect")
			if kind == "key" {
				press("confirm")
			}
			completeOperation(t, other)
			if other.connectionError != "" {
				t.Fatal("unlocked window failed to reconnect", other.connectionError)
			}
			if kind == "key" {
				press("0.connect")
			} else {
				press("0.credential")
			}
			press("forget")
			finishPasswordDeletion(t, other, p)
			if _, err := other.passwords.store.get(p.passwordAccount()); !errors.Is(err, vault.ErrNotFound) {
				t.Fatal("credential still present")
			}
		})
	}
}

func deviceWindow(t *testing.T, m *memoryPasswords) (*Desktop, func(string)) {
	t.Helper()
	d := newDesktop(t.Context(), func() {})
	d.sshCoreDir = fixtureCoreDir(t)
	d.passwords.device = &sshVault{true, m.get, m.prepareWrite, m.remove}
	t.Cleanup(d.Close)
	return d, connectionUI(t, d, new(input.Router))
}

func TestSSHDevicePassword(t *testing.T) {
	connectionHome(t)
	remote, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	p := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, _ string) {
		defer ch.Close()
		_ = core.Serve(ch, remote)
	})
	home := connectionHome(t)
	m := &memoryPasswords{items: make(map[string]string)}
	d, click := deviceWindow(t, m)
	d.show("apla.connection")
	// An old profile with neither a saved password nor an explicit opt-out.
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("saving old profile")
	}
	d.loadPrefs()
	click("0.connect")
	if d.busy || !d.ssh.remember.Value || d.ssh.createVault || m.reads != 0 {
		t.Fatal("first login should prompt only for the SSH password")
	}
	d.ssh.secret.Insert("invalid")
	click("confirm")
	completeOperation(t, d)
	if m.writes != 0 || d.prefs.Servers[0].Remember || !d.ssh.manual {
		t.Fatal("stored a rejected login")
	}
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	completeOperation(t, d)
	saved := d.prefs.Servers[0]
	if d.client == nil || !saved.Remember || saved.DeviceID == "" || m.items[saved.passwordAccount()] != fixturePassword || m.writes != 1 || d.passwords.store != nil {
		t.Fatal("first login did not persist one system credential")
	}
	checkPasswordPrivacy(t, d)
	d.Close()
	next, press := deviceWindow(t, m)
	next.show("apla.connection")
	press("0.connect")
	if !next.connecting {
		t.Fatal("saved password required interaction in a new window")
	}
	completeOperation(t, next)
	previous := next.client
	if previous == nil || m.reads != 1 || m.writes != 1 {
		t.Fatal("automatic sign-in failed")
	}
	next.active.rpcProgress = "running"
	press("0.connect")
	if next.ssh.mode != "reconnect" || next.busy || m.reads != 1 {
		t.Fatal("automatic sign-in skipped task confirmation")
	}
	press("confirm")
	completeOperation(t, next)
	if next.client == previous || m.reads != 2 || m.writes != 1 {
		t.Fatal("confirmed reconnect required another password")
	}
	next.Close()
	browser, _ := deviceWindow(t, m)
	endpoint := sshPrefix + p.address()
	browser.chooseWorkspaceTarget()
	browser.selectWorkspaceTarget(endpoint, 0)
	if !browser.connecting {
		t.Fatal("opening SSH folder required another password")
	}
	completeOperation(t, browser)
	if browser.client == nil || browser.picker.client != browser.client || browser.intent.endpoint != "" || m.reads != 3 || m.writes != 1 {
		t.Fatal("automatic sign-in lost the folder request")
	}
	select {
	case result := <-browser.picker.pending:
		if result.err != nil || result.dir.Path == "" {
			t.Fatal("failed to browse the remote folder")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("folder browser did not finish")
	}
	browser.clearPicker()
	browser.chooseWorkspaceTarget()
	browser.selectWorkspaceTarget(endpoint, 0)
	if browser.busy || browser.picker.client != browser.client || m.reads != 3 {
		t.Fatal("live workspace dialed again")
	}
	browser.clearPicker()
	checkPasswordPrivacy(t, browser)
	data, err := os.ReadFile(filepath.Join(home, "AplaResearch", "Config", "state.vscdb"))
	if err != nil || bytes.Contains(data, []byte(fixturePassword)) {
		t.Fatal("database privacy check failed")
	}
}

func TestSSHDevicePasswordReplacement(t *testing.T) {
	connectionHome(t)
	p := connectionServer(t, func(int) string { return "" })
	p.Remember, p.DeviceID = true, "old"
	account := p.passwordAccount()
	m := &memoryPasswords{items: map[string]string{account: "expired"}}
	d, click := deviceWindow(t, m)
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("saving device profile")
	}
	d.show("apla.connection")
	click("0.connect")
	completeOperation(t, d)
	if d.client != nil || d.ssh.mode != "auth" || !d.ssh.manual || m.reads != 1 || m.writes != 0 || d.ssh.secret.Text() != "" {
		t.Fatal("expired password was retried or exposed")
	}
	m.writeErr = errors.New(replacementPassword)
	d.ssh.secret.Insert(replacementPassword)
	click("confirm")
	completeOperation(t, d)
	if d.client == nil || d.prefs.Servers[0] != p || len(m.items) != 1 || !strings.Contains(d.notices.history[len(d.notices.history)-1].message, "系统凭据库") {
		t.Fatal("storage failure lost login, old reference or warning")
	}
	checkPasswordPrivacy(t, d)
	m.writeErr = nil
	for _, err := range []error{vault.ErrNotFound, errors.New(fixturePassword)} {
		m.readErr = err
		click("0.connect")
		completeOperation(t, d)
		if !d.ssh.manual || d.ssh.mode != "auth" || !strings.Contains(d.connectionError, "手动输入") {
			t.Fatal("failed read did not allow manual entry")
		}
		checkPasswordPrivacy(t, d)
		click("cancel")
	}
	m.readErr = nil
	click("0.credential")
	click("replace")
	d.ssh.secret.Insert(replacementPassword)
	click("confirm")
	completeOperation(t, d)
	finishPasswordDeletion(t, d, p)
	saved := d.prefs.Servers[0]
	if saved.DeviceID == p.DeviceID || m.items[saved.passwordAccount()] != replacementPassword || len(m.items) != 1 {
		t.Fatal("replacement did not retire the old device password")
	}
	stale, press := deviceWindow(t, m)
	stale.show("apla.connection")
	click("0.credential")
	click("forget")
	finishPasswordDeletion(t, d, saved)
	if d.prefs.Servers[0].Remember || d.prefs.Servers[0].DeviceID != "" || len(m.items) != 0 {
		t.Fatal("forget did not remove device reference and credential")
	}
	press("0.connect")
	completeOperation(t, stale)
	if m.reads != 3 || !stale.ssh.manual {
		t.Fatal("stale window read a forgotten password")
	}
	click("cancel")
	d.loadPrefs()
	click("0.connect")
	if d.busy || d.ssh.remember.Value {
		t.Fatal("explicit opt-out did not persist")
	}
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	completeOperation(t, d)
	if len(m.items) != 0 || m.writes != 2 {
		t.Fatal("forgotten password was saved without consent")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHDevicePasswordMigrationRequiresUnlockAndConsent(t *testing.T) {
	connectionHome(t)
	const master = "test vault master"
	p := connectionServer(t, func(int) string { return "" })
	p.Remember = true
	db, err := vault.Unlock(master, true)
	if err != nil {
		t.Fatal(err)
	}
	write, err := db.PrepareWrite(p.passwordAccount())
	if err != nil || write([]byte(fixturePassword)) != nil {
		t.Fatal("prepare password in locked database")
	}
	m := &memoryPasswords{items: make(map[string]string)}
	d, click := deviceWindow(t, m)
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("saving encrypted profile")
	}
	d.show("apla.connection")
	click("0.connect")
	if d.busy || d.ssh.movePassword.Value || d.passwords.store != nil {
		t.Fatal("bypassed the master password or implicitly selected migration")
	}
	d.ssh.master.Insert(master)
	click("confirm")
	completeOperation(t, d)
	if d.client == nil || m.reads+m.writes != 0 || d.prefs.Servers[0] != p {
		t.Fatal("database login silently migrated the password")
	}
	another, press := deviceWindow(t, m)
	another.show("apla.connection")
	press("0.connect")
	another.ssh.movePassword.Value = true
	another.ssh.master.Insert("incorrect")
	press("confirm")
	completeOperation(t, another)
	if another.client != nil || m.writes != 0 || another.passwords.store != nil {
		t.Fatal("migrated a locked password")
	}
	another.ssh.master.Insert(master)
	press("confirm")
	completeOperation(t, another)
	finishPasswordDeletion(t, another, p)
	saved := another.prefs.Servers[0]
	if another.client == nil || saved.DeviceID == "" || m.items[saved.passwordAccount()] != fixturePassword || m.writes != 1 {
		t.Fatal("failed to migrate after unlock")
	}
	if _, err := db.Get(p.passwordAccount()); !errors.Is(err, vault.ErrNotFound) {
		t.Fatal("old database record not removed")
	}
	checkPasswordPrivacy(t, another)
}

func TestSSHDevicePasswordConflict(t *testing.T) {
	connectionHome(t)
	p := connectionServer(t, func(int) string { return "" })
	p.Remember, p.DeviceID = true, "existing"
	m := &memoryPasswords{items: map[string]string{p.passwordAccount(): fixturePassword}}
	d, click := deviceWindow(t, m)
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("saving device profile")
	}
	other, _ := deviceWindow(t, m)
	d.show("apla.connection")
	click("0.credential")
	click("replace")
	d.ssh.secret.Insert(replacementPassword)
	click("confirm")
	select {
	case r := <-d.done:
		pending := d.passwords.saving
		if r.err != nil || len(m.items) != 2 || pending.DeviceID == p.DeviceID {
			t.Fatal("premature overwrite before profile commit")
		}
		if !other.setRemember(0, false) {
			t.Fatal("forget in second window")
		}
		finishPasswordDeletion(t, other, p)
		d.complete(r)
		finishPasswordDeletion(t, d, pending)
		if len(m.items) != 0 || d.prefs.Servers[0].Remember || d.client == nil {
			t.Fatal("concurrent replacement restored forgotten password")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("password replacement timed out")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHDeviceForgetDuringRead(t *testing.T) {
	connectionHome(t)
	p := connectionServer(t, func(int) string { return "" })
	p.Remember, p.DeviceID = true, "existing"
	m := &memoryPasswords{items: map[string]string{p.passwordAccount(): fixturePassword}}
	d, click := deviceWindow(t, m)
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("saving device profile")
	}
	other, _ := deviceWindow(t, m)
	started, proceed := make(chan struct{}), make(chan struct{})
	d.passwords.device.get = func(account string) ([]byte, error) {
		value, err := m.get(account)
		close(started)
		select {
		case <-proceed:
			return value, err
		case <-t.Context().Done():
			return nil, t.Context().Err()
		}
	}
	d.show("apla.connection")
	click("0.connect")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("device prompt did not open")
	}
	if !other.setRemember(0, false) {
		t.Fatal("forget in second window")
	}
	finishPasswordDeletion(t, other, p)
	close(proceed)
	completeOperation(t, d)
	if d.client != nil || !d.ssh.manual || !strings.Contains(d.connectionError, "授权已变化") {
		t.Fatal("used a password forgotten during the device prompt")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHDevicePasswordHostKey(t *testing.T) {
	connectionHome(t)
	p := connectionServer(t, func(int) string { return "" })
	p.Remember, p.DeviceID = true, "saved"
	original := p.passwordAccount()
	p.Fingerprint = "SHA256:other"
	if p.passwordAccount() == original {
		t.Fatal("credential not bound to host key")
	}
	m := &memoryPasswords{items: map[string]string{p.passwordAccount(): fixturePassword}}
	d, click := deviceWindow(t, m)
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("save profile")
	}
	d.show("apla.connection")
	click("0.connect")
	completeOperation(t, d)
	if d.ssh.mode != "blocked" || d.client != nil || m.writes != 0 || d.prefs.Servers[0] != p {
		t.Fatal("saved credential bypassed a changed host key")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHCredentialWindowClose(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	d, m, _ := passwordDesktop(t, p)
	d.openSSH(0)
	d.ssh.remember.Value = true
	d.ssh.secret.Insert(fixturePassword)
	d.submitSSH()
	select {
	case r := <-d.done:
		if r.client == nil || len(m.items) != 1 {
			t.Fatal("expected pending credential")
		}
		d.done <- r
		d.Close()
		if len(m.items) != 0 {
			t.Fatal("closing before adoption left an orphan credential")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing connection response")
	}
}

func TestSSHLegacyImportFailed(t *testing.T) {
	p := sshProfile{Auth: "password", Target: "alice@lab", Fingerprint: "SHA256:fixture", LegacyPassword: true}
	d, m, click := passwordDesktop(t, p)
	d.passwords.legacyGet = func(string) (string, error) { return "", vault.ErrNotFound }
	click("0.connect")
	click("import")
	click("confirm")
	completeOperation(t, d)
	if d.ssh.mode != "auth" || d.ssh.remember.Value || d.ssh.importLegacy || m.writes != 0 || !d.prefs.Servers[0].LegacyPassword {
		t.Fatal("failed import selected password saving for manual input")
	}
}

func TestSSHRememberPassword(t *testing.T) {
	p := connectionServer(t, func(n int) string {
		if n == 4 {
			return "fixture refused " + replacementPassword
		}
		return ""
	})
	account := p.passwordAccount()
	p.Fingerprint = ""
	d, m, click := passwordDesktop(t, p)
	click("0.connect")
	completeOperation(t, d)
	if d.ssh.mode != "verify" || m.reads+m.writes != 0 {
		t.Fatal("unverified host touched vault")
	}
	click("confirm")
	if !d.ssh.remember.Value || d.prefs.Servers[0].Remember || m.reads+m.writes != 0 {
		t.Fatal("default saving should wait for a successful connection")
	}
	d.ssh.secret.Insert(fixturePassword)
	old := d.ssh.secret
	click("confirm")
	completeOperation(t, d)
	if old.Text() != "" || d.client == nil || !d.prefs.Servers[0].Remember || m.items[account] != fixturePassword || m.writes != 1 || m.reads != 0 {
		t.Fatal("first successful login did not save password")
	}
	checkPasswordPrivacy(t, d)
	d.loadPrefs()
	d.connect(p.address())
	click("")
	if d.busy || !d.ssh.remember.Value || d.ssh.secret.Text() != "" || m.reads != 0 {
		t.Fatal("opening a saved target read or exposed password")
	}
	click("confirm")
	completeOperation(t, d)
	if m.reads != 1 || m.writes != 1 || d.connectionError != "" {
		t.Fatal("saved login failed or rewrote stored password")
	}
	click("0.credential")
	click("replace")
	for _, value := range []string{"rejected", replacementPassword} {
		d.ssh.secret.Insert(value)
		click("confirm")
		completeOperation(t, d)
		if d.connectionError == "" || !d.ssh.manual || d.ssh.secret.Text() != "" || m.items[account] != fixturePassword || m.writes != 1 {
			t.Fatal("failed auth or list replaced previous password")
		}
		checkPasswordPrivacy(t, d)
	}
	d.ssh.secret.Insert(replacementPassword)
	click("confirm")
	completeOperation(t, d)
	if m.items[account] != replacementPassword || m.writes != 2 || m.reads != 1 {
		t.Fatal("replacement did not save after successful list")
	}
	click("0.credential")
	click("replace")
	d.ssh.remember.Value = false
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	completeOperation(t, d)
	finishPasswordDeletion(t, d, d.prefs.Servers[0])
	if d.prefs.Servers[0].Remember || len(m.items) != 0 || m.removes != 1 || m.writes != 2 {
		t.Fatal("opting out did not retire previous credential")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHPasswordErrors(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	p.Remember = true
	d, m, click := passwordDesktop(t, p)
	m.items[p.passwordAccount()] = fixturePassword
	click("0.credential")
	for _, err := range []error{vault.ErrNotFound, errors.New(fixturePassword)} {
		m.readErr = err
		click("confirm")
		completeOperation(t, d)
		if d.ssh.mode != "auth" || !d.ssh.manual || !strings.Contains(d.connectionError, "手动输入") {
			t.Fatal("missing manual fallback")
		}
		checkPasswordPrivacy(t, d)
		click("replace")
	}
	click("replace")
	m.writeErr = errors.New(replacementPassword)
	d.ssh.secret.Insert(replacementPassword)
	click("confirm")
	completeOperation(t, d)
	if d.client == nil || d.connectionError != "" || m.reads != 2 || m.writes != 1 || m.items[p.passwordAccount()] != fixturePassword || !strings.Contains(d.notices.history[len(d.notices.history)-1].message, "应用数据库") {
		t.Fatal("failed database write lost client, previous password, or warning")
	}
	m.removeErr = errors.New(fixturePassword)
	click("0.credential")
	click("forget")
	finishPasswordDeletion(t, d, p)
	if d.prefs.Servers[0].Remember || d.ssh.remember.Value || !strings.Contains(d.notices.history[len(d.notices.history)-1].message, "删除") {
		t.Fatal("forget did not disable future reads and warn on delete failure")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHPasswordCleanup(t *testing.T) {
	p := sshProfile{Target: "alice@Lab", Auth: "password", Fingerprint: "SHA256:fixture", Remember: true}
	for _, edit := range []string{"name", "user", "host", "port", "key", "fingerprint", "remove", "shared", "conflict"} {
		t.Run(edit, func(t *testing.T) {
			d, m, click := passwordDesktop(t, p)
			m.items[p.passwordAccount()] = fixturePassword
			if edit == "shared" || edit == "fingerprint" {
				other := p
				other.Target, other.Port = "alice@lab", 22
				if edit == "fingerprint" {
					other.Target, other.Fingerprint = "bob@Lab", "SHA256:other"
				}
				d.prefs.Servers = append(d.prefs.Servers, other)
				if !d.savePrefs() {
					t.Fatal("cannot save second profile")
				}
			}
			if edit == "remove" || edit == "shared" {
				click("0.remove")
				click("confirm")
			} else {
				d.editSSH(0, p)
				switch edit {
				case "name":
					d.ssh.name.SetText("work")
					d.ssh.host.SetText("lab")
				case "user":
					d.ssh.user.SetText("Alice")
				case "host":
					d.ssh.host.SetText("lab2")
				case "port":
					d.ssh.port.SetText("2222")
				case "key":
					d.ssh.useKey = true
					d.ssh.path.SetText("~/keys/lab")
				case "conflict":
					other := newDesktop(t.Context(), func() {})
					other.prefs.Servers[0].Name = "updated"
					if !other.savePrefs() {
						t.Fatal("cannot save concurrent change")
					}
					d.ssh.user.SetText("different")
				}
				d.saveSSH()
			}
			d.loadPrefs()
			if edit == "name" || edit == "shared" || edit == "conflict" {
				if len(d.passwords.deleting) != 0 || !d.prefs.Servers[0].Remember || d.prefs.Servers[0].passwordAccount() != p.passwordAccount() {
					t.Fatal("in-use password lost after rename, shared removal or save conflict")
				}
				return
			}
			finishPasswordDeletion(t, d, p)
			if m.removes != 1 || len(m.items) != 0 || len(d.prefs.Servers) > 0 && d.prefs.Servers[0].Remember {
				t.Fatal("committed change did not retire password")
			}
		})
	}
}

func TestSSHPasswordNewSaveFailure(t *testing.T) {
	for _, failure := range []string{"store", "preferences"} {
		t.Run(failure, func(t *testing.T) {
			p := connectionServer(t, func(int) string { return "" })
			d, m, _ := passwordDesktop(t, p)
			d.openSSH(0)
			d.ssh.remember.Value = true
			d.ssh.secret.Insert(fixturePassword)
			if failure == "store" {
				m.writeErr = errors.New(fixturePassword)
			} else {
				other := newDesktop(t.Context(), func() {})
				other.prefs.Servers = nil
				if !other.savePrefs() {
					t.Fatal("cannot remove profile from second window")
				}
			}
			d.submitSSH()
			completeOperation(t, d)
			if failure == "preferences" {
				finishPasswordDeletion(t, d, p)
			}
			if d.client == nil || len(m.items) != 0 || len(d.prefs.Servers) > 0 && d.prefs.Servers[0].Remember {
				t.Fatal("failed save left an orphan password or lost active client")
			}
			checkPasswordPrivacy(t, d)
		})
	}
}

func pausePasswordWrite(t *testing.T, d *Desktop, m *memoryPasswords, value string) chan struct{} {
	t.Helper()
	started, proceed := make(chan struct{}), make(chan struct{})
	d.passwords.store.prepareWrite = func(account string) (func([]byte) error, error) {
		return func(value []byte) error {
			close(started)
			select {
			case <-proceed:
				return m.put(account, string(value))
			case <-t.Context().Done():
				return t.Context().Err()
			}
		}, nil
	}
	d.openSSH(0)
	d.ssh.manual = true
	d.ssh.remember.Value = true
	d.ssh.secret.Insert(value)
	d.submitSSH()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("background write did not start")
	}
	return proceed
}

func TestSSHPasswordPendingWrite(t *testing.T) {
	p := connectionServer(t, func(int) string { return "warning" })
	d, m, _ := passwordDesktop(t, p)
	proceed := pausePasswordWrite(t, d, m, fixturePassword)
	other := newDesktop(t.Context(), func() {})
	other.prefs.Servers = nil
	if !other.savePrefs() || !d.savePrefs() || d.ssh.mode != "" {
		t.Fatal("did not invalidate pending form")
	}
	close(proceed)
	completeOperation(t, d)
	finishPasswordDeletion(t, d, p)
	if len(m.items) != 0 || d.client == nil || d.warning == "" {
		t.Fatal("orphaned a password, lost the client or dropped the warning")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHPasswordReplacementAcrossWindows(t *testing.T) {
	for _, change := range []string{"forget", "remove", "rememberAgain"} {
		t.Run(change, func(t *testing.T) {
			p := connectionServer(t, func(int) string { return "" })
			p.Remember = true
			a, m, _ := passwordDesktop(t, p)
			m.items[p.passwordAccount()] = fixturePassword
			b := newDesktop(t.Context(), func() {})
			t.Cleanup(b.Close)
			b.passwords.store = &sshVault{true, m.get, m.prepareWrite, m.remove}
			proceed := pausePasswordWrite(t, a, m, replacementPassword)
			if change == "remove" {
				click := connectionUI(t, b, new(input.Router))
				click("0.remove")
				click("confirm")
			} else if !b.setRemember(0, false) {
				t.Fatal("cannot forget password in second window")
			}
			finishPasswordDeletion(t, b, p)
			if len(m.items) != 0 {
				t.Fatal("second window did not delete password")
			}
			if change == "rememberAgain" {
				// A sees the forget, but misses another saved reference to the same account.
				if !a.savePrefs() {
					t.Fatal("cannot refresh first window")
				}
				p.Name = "second profile"
				b.prefs.Servers = append(b.prefs.Servers, p)
				if !b.savePrefs() {
					t.Fatal("cannot save shared profile")
				}
			}
			close(proceed)
			completeOperation(t, a)
			if a.passwords.deleting[p.passwordAccount()] != nil {
				finishPasswordDeletion(t, a, p)
			}
			if change == "rememberAgain" {
				if m.removes != 1 || m.items[p.passwordAccount()] != replacementPassword {
					t.Fatal("late cleanup deleted a password still referenced on disk")
				}
			} else {
				if len(m.items) != 0 || m.removes != 2 {
					t.Fatal("late replacement restored a forgotten password")
				}
				// Even before A reloads, a stale opt-in must not reach the vault.
				a.openSSH(0)
				a.submitSSH()
				completeOperation(t, a)
				if m.reads != 0 || !a.ssh.manual {
					t.Fatal("stale window tried to access a forgotten password")
				}
			}
			checkPasswordPrivacy(t, a)
			checkPasswordPrivacy(t, b)
		})
	}
}

func TestSSHPasswordDisconnectedCandidate(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	d, m, _ := passwordDesktop(t, p)
	d.openSSH(0)
	d.ssh.remember.Value = true
	d.ssh.secret.Insert(fixturePassword)
	d.submitSSH()
	select {
	case r := <-d.done:
		if r.client == nil || m.writes != 1 {
			t.Fatal("candidate did not reach the password write")
		}
		r.client.Close()
		d.complete(r)
	case <-time.After(5 * time.Second):
		t.Fatal("missing connection response")
	}
	finishPasswordDeletion(t, d, p)
	if len(m.items) != 0 || d.client != nil || d.prefs.Servers[0].Remember {
		t.Fatal("rejected candidate left a saved password")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHPasswordEOF(t *testing.T) {
	p := connectionServer(t, func(int) string { return "exit-127" })
	d, m, click := passwordDesktop(t, p)
	click("0.connect")
	d.ssh.remember.Value = true
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	select {
	case r := <-d.done:
		var exit *ssh.ExitError
		if !errors.As(r.err, &exit) || exit.ExitStatus() != 127 || !strings.Contains(r.err.Error(), "apla-core") || !strings.Contains(r.err.Error(), "自动部署") || strings.Contains(r.err.Error(), "PATH") {
			t.Fatal("SSH exit status or deployment guidance missing")
		}
		d.complete(r)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out diagnosing EOF")
	}
	if m.writes != 0 || d.prefs.Servers[0].Remember || d.ssh.secret.Text() != "" {
		t.Fatal("SSH exit saved password or kept editor")
	}
	checkPasswordPrivacy(t, d)
}
