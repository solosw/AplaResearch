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
			press("confirm")
			completeOperation(t, other)
			if other.connectionError != "" {
				t.Fatal("unlocked window failed to reconnect", other.connectionError)
			}
			press("0.connect")
			press("forget")
			finishPasswordDeletion(t, other, p)
			if _, err := other.passwords.store.get(p.passwordAccount()); !errors.Is(err, vault.ErrNotFound) {
				t.Fatal("credential still present")
			}
		})
	}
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
	if d.ssh.remember.Value || d.prefs.Servers[0].Remember || m.reads+m.writes != 0 {
		t.Fatal("remember must be opt-in")
	}
	d.ssh.remember.Value = true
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
	click("0.connect")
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
	click("0.connect")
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
	click("0.connect")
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
	click("0.connect")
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
