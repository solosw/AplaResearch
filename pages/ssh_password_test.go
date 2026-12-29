package pages

import (
	"bytes"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"golang.org/x/crypto/ssh"
)

func passwordDesktop(t *testing.T, p sshProfile) (*Desktop, func(string)) {
	t.Helper()
	connectionHome(t)
	d := newDesktop(t.Context(), func() {})
	d.sshCoreDir = fixtureCoreDir(t)
	t.Cleanup(d.Close)
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("could not save fixture profile")
	}
	d.show("apla.connection")
	return d, connectionUI(t, d, new(input.Router))
}

func checkPasswordPrivacy(t *testing.T, d *Desktop) {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, "AplaResearch", "Config")
	text, err := storedPrefs(config)
	if err != nil {
		t.Fatal(err)
	}
	if d.prefs.Servers[0].Auth == "key" || d.passwords.put == nil {
		data, err := os.ReadFile(filepath.Join(config, "state.vscdb"))
		if err != nil {
			t.Fatal(err)
		}
		text += string(data)
	}
	text += d.connectionError + d.warning + d.ssh.problem
	for _, n := range d.notices.history {
		text += n.message
	}
	for _, secret := range []string{fixturePassword, replacementPassword, "PRIVATE KEY-----", "ssh_vault", "ssh_credentials", "SavedCredential", "DeviceID"} {
		if strings.Contains(text, secret) {
			t.Fatal("credential or obsolete persistence metadata leaked")
		}
	}
}

func fakeSSHVault() (sshVault, *sync.Map) {
	items := new(sync.Map)
	return sshVault{
		get: func(name string) ([]byte, error) {
			item, ok := items.Load(name)
			if !ok {
				return nil, os.ErrNotExist
			}
			return bytes.Clone(item.([]byte)), nil
		},
		put: func(name string, value []byte) error {
			items.Store(name, bytes.Clone(value))
			return nil
		},
		remove: func(name string) error { items.Delete(name); return nil },
	}, items
}

func checkSSHPasswordRow(t *testing.T, p sshProfile, want string) {
	t.Helper()
	dir, err := prefsDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir.Name(), "state.vscdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var password, kind string
	err = db.QueryRow("SELECT password, typeof(password) FROM ssh_passwords WHERE account = ?", p.account()).Scan(&password, &kind)
	if want == "" {
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("expected no saved password", err)
		}
	} else if err != nil || password != want || kind != "text" {
		t.Fatal("expected plaintext password in SQLite", err)
	}
}

func TestSSHLoginRestart(t *testing.T) {
	for _, kind := range []string{"password", "key"} {
		t.Run(kind, func(t *testing.T) {
			var pub ssh.PublicKey
			var path string
			if kind == "key" {
				_, priv, err := ed25519.GenerateKey(nil)
				if err != nil {
					t.Fatal(err)
				}
				pub, err = ssh.NewPublicKey(priv.Public())
				if err != nil {
					t.Fatal(err)
				}
				block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "fixture", []byte(fixturePassword))
				if err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(t.TempDir(), "login-key")
				if err := os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
					t.Fatal(err)
				}
			}
			p := connectionServerAuth(t, func(int) string { return "" }, serveFixtureCore, pub)
			p.Auth = kind
			store, items := fakeSSHVault()
			d, click := passwordDesktop(t, p)
			d.vault, d.passwords = store, databasePasswords()
			click("0.connect")
			d.ssh.path.SetText(path)
			d.ssh.secret.Insert(fixturePassword)
			click("confirm")
			completeOperation(t, d)
			saved := d.prefs.Servers[0]
			if saved.account() == "" || saved.KeyPath != path || len(d.sshLogins) != 0 || d.client == nil {
				t.Fatal("credential was not saved", d.connectionError)
			}
			if kind == "password" {
				checkSSHPasswordRow(t, saved, fixturePassword)
				if _, ok := items.Load(saved.account()); ok {
					t.Fatal("password was sent to system credential storage")
				}
			} else {
				checkSSHPasswordRow(t, saved, "")
				if item, ok := items.Load(saved.account()); !ok || string(item.([]byte)) != fixturePassword {
					t.Fatal("missing key passphrase in the vault")
				}
			}
			checkPasswordPrivacy(t, d)
			d.Close()
			restart := func() *Desktop {
				next := newDesktop(t.Context(), func() {})
				next.vault, next.passwords, next.sshCoreDir = store, databasePasswords(), d.sshCoreDir
				t.Cleanup(next.Close)
				return next
			}
			fresh, stale := restart(), restart()
			fresh.connect(p.address())
			completeOperation(t, fresh)
			if fresh.client == nil || fresh.prefs.Servers[0] != saved {
				t.Fatal("automatic login failed", fresh.connectionError)
			}
			checkPasswordPrivacy(t, fresh)
			fresh.show("apla.connection")
			connectionUI(t, fresh, new(input.Router))("0.forget")
			if fresh.prefs.Servers[0].LoginRef != "" || fresh.prefs.Servers[0].KeyPath != "" {
				t.Fatal("reference retained")
			}
			if len(fresh.sshRemovals) != 1 {
				t.Fatal("no deletion requested")
			}
			select {
			case err := <-fresh.sshRemovals[0]:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("credential removal stalled")
			}
			if _, ok := items.Load(saved.account()); ok {
				t.Fatal("credential retained")
			}
			checkSSHPasswordRow(t, saved, "")
			stale.vault.get = func(string) ([]byte, error) { t.Error("stale lookup"); return nil, os.ErrNotExist }
			stale.connect(p.address())
			completeOperation(t, stale)
			if stale.client != nil || stale.ssh.mode != "auth" {
				t.Fatal("a stale window reused a forgotten login")
			}
		})
	}
}

func TestSSHLoginReplace(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	p.LoginRef = "test-old-password"
	d, click := passwordDesktop(t, p)
	d.passwords = databasePasswords()
	if err := d.passwords.put(p.account(), []byte("wrong")); err != nil {
		t.Fatal(err)
	}
	click("0.connect")
	completeOperation(t, d)
	if d.ssh.mode != "auth" || d.ssh.useSaved || d.client != nil {
		t.Fatal("expected manual fallback")
	}
	d.ssh.secret.Insert(replacementPassword)
	click("confirm")
	completeOperation(t, d)
	saved := d.prefs.Servers[0]
	if saved.account() == p.account() || len(d.sshRemovals) != 1 {
		t.Fatal("password replacement did not retire the previous login")
	}
	if err := <-d.sshRemovals[0]; err != nil {
		t.Fatal(err)
	}
	checkSSHPasswordRow(t, p, "")
	checkSSHPasswordRow(t, saved, replacementPassword)
	checkPasswordPrivacy(t, d)
}

func TestSSHLoginSaveFailure(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	d, click := passwordDesktop(t, p)
	d.passwords.put = func(string, []byte) error { return errors.New(fixturePassword) }
	click("0.connect")
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	completeOperation(t, d)
	if d.client == nil || d.prefs.Servers[0].LoginRef != "" || len(d.sshLogins) != 1 {
		t.Fatal("wrong fallback")
	}
	checkPasswordPrivacy(t, d)
}

func TestSSHSessionPassword(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	if err := json.Unmarshal([]byte(`{"SavedCredential":true,"Remember":true,"DeviceID":"old-ref"}`), &p); err != nil {
		t.Fatal(err)
	}
	d, click := passwordDesktop(t, p)
	click("0.connect")
	if d.busy || d.ssh.mode != "auth" || d.ssh.secret.Mask == 0 {
		t.Fatal("expected masked password form without legacy reads")
	}
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	completeOperation(t, d)
	if d.client == nil || d.ssh.secret != nil || len(d.sshLogins) != 1 {
		t.Fatal("login did not succeed", d.connectionError)
	}
	for _, attempt := range []string{"reconnect", "target", "workspace"} {
		old := d.client
		switch attempt {
		case "reconnect":
			click("0.connect")
		case "target":
			d.connect(p.address())
		case "workspace":
			old.Close()
			d.checkConnections()
			if d.busy || d.connecting {
				t.Fatal("unexpected background reconnect")
			}
			d.show("apla.workspace")
			d.chooseWorkspaceTarget()
			d.selectWorkspaceTarget(sshPrefix+p.address(), 0)
		}
		if !d.connecting {
			t.Fatal(attempt, "did not authenticate automatically")
		}
		completeOperation(t, d)
		if d.connectionError != "" || d.client == old || d.client == nil {
			t.Fatal(attempt, d.connectionError)
		}
	}
	checkPasswordPrivacy(t, d)
	other := New(t.Context(), p.address(), func() {})
	defer other.Close()
	if other.busy || other.ssh.mode != "auth" || len(other.sshLogins) != 0 {
		t.Fatal("fresh desktop unexpectedly reused password")
	}
	d.show("apla.connection")
	cached := d.sshLogins[p.identity()].secret
	click("0.forget")
	if len(d.sshLogins) != 0 || !bytes.Equal(cached, make([]byte, len(cached))) {
		t.Fatal("forgotten password retained")
	}
	click("0.connect")
	if d.busy || d.ssh.mode != "auth" {
		t.Fatal("forgotten credentials reused")
	}
}

func TestSSHSessionPasswordRejected(t *testing.T) {
	p := connectionServer(t, func(int) string { return "" })
	d, click := passwordDesktop(t, p)
	d.sshLogins[p.identity()] = sshLogin{secret: []byte("bad")}
	click("0.connect")
	completeOperation(t, d)
	if d.ssh.mode != "auth" || d.client != nil || d.busy || len(d.sshLogins) > 0 || d.ssh.secret.Text() != "" {
		t.Fatal("rejected password should fall back to input once", d.connectionError)
	}
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	completeOperation(t, d)
	if d.client == nil || len(d.sshLogins) != 1 {
		t.Fatal("manual login failed")
	}
	click("0.edit")
	d.ssh.user.SetText("bob")
	click("confirm")
	if len(d.sshLogins) > 0 {
		t.Fatal("identity change kept login")
	}
}

func TestSSHSessionPasswordClose(t *testing.T) {
	p := sshProfile{Target: "alice@lab", Auth: "password", Fingerprint: "saved"}
	connectionHome(t)
	d := newDesktop(t.Context(), func() {})
	secret, pending := []byte(fixturePassword), []byte(replacementPassword)
	d.sshLogins[p.identity()] = sshLogin{secret: secret}
	d.ssh.pending.secret = pending
	d.Close()
	if len(d.sshLogins) != 0 || !bytes.Equal(secret, make([]byte, len(secret))) || !bytes.Equal(pending, make([]byte, len(pending))) {
		t.Fatal("desktop kept a password after close")
	}
}

func TestSSHPrivateKeySession(t *testing.T) {
	for _, kind := range []string{"unencrypted", "encrypted"} {
		t.Run(kind, func(t *testing.T) {
			encrypted := kind == "encrypted"
			_, secret, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			pub, err := ssh.NewPublicKey(secret.Public())
			if err != nil {
				t.Fatal(err)
			}
			p := connectionServerAuth(t, func(int) string { return "" }, serveFixtureCore, pub)
			var key *pem.Block
			if encrypted {
				key, err = ssh.MarshalPrivateKeyWithPassphrase(secret, "test", []byte(fixturePassword))
			} else {
				key, err = ssh.MarshalPrivateKey(secret, "test")
			}
			if err != nil {
				t.Fatal(err)
			}
			p.Auth, p.KeyPath = "key", filepath.Join(t.TempDir(), "key")
			if err = os.WriteFile(p.KeyPath, pem.EncodeToMemory(key), 0600); err != nil {
				t.Fatal(err)
			}
			d, click := passwordDesktop(t, p)
			d.connect(p.address())
			if !d.connecting {
				t.Fatal("configured path not tried automatically")
			}
			completeOperation(t, d)
			if encrypted {
				if d.client != nil || d.ssh.mode != "auth" || d.ssh.secret.Mask == 0 || d.ssh.path.Text() != p.KeyPath || !strings.Contains(d.ssh.problem, "口令") {
					t.Fatal("no passphrase prompt", d.connectionError)
				}
				d.ssh.secret.Insert(fixturePassword)
				click("confirm")
				completeOperation(t, d)
			}
			if d.client == nil {
				t.Fatal(d.connectionError)
			}
			old := d.client
			click("0.connect")
			completeOperation(t, d)
			if d.client == old || d.connectionError != "" || d.prefs.Servers[0].KeyPath != p.KeyPath {
				t.Fatal("could not reconnect with file", d.connectionError)
			}
			checkPasswordPrivacy(t, d)
			if err := os.Remove(p.KeyPath); err != nil {
				t.Fatal(err)
			}
			click("0.connect")
			completeOperation(t, d)
			if d.ssh.mode != "auth" || d.connectionError == "" || len(d.sshLogins) > 0 {
				t.Fatal("used a private key copy or retained invalid login")
			}
		})
	}
}

func TestSSHPasswordPrivacy(t *testing.T) {
	p := connectionServer(t, func(n int) string {
		if n == 0 {
			return fixturePassword
		}
		return "warning"
	})
	d, click := passwordDesktop(t, p)
	click("0.connect")
	for n := 0; n < 2; n++ {
		d.ssh.secret.Insert(fixturePassword)
		click("confirm")
		completeOperation(t, d)
		checkPasswordPrivacy(t, d)
		if n == 0 && (d.client != nil || d.connectionError == "" || len(d.sshLogins) > 0) {
			t.Fatal("bad initial list cached login")
		}
	}
	if d.client == nil || d.warning == "" {
		t.Fatal("expected hidden warning")
	}
}

func TestSSHPasswordEOF(t *testing.T) {
	p := connectionServer(t, func(int) string { return "exit-127" })
	d, click := passwordDesktop(t, p)
	click("0.connect")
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
	if len(d.sshLogins) != 0 || d.ssh.secret.Text() != "" {
		t.Fatal("SSH exit cached password or kept editor")
	}
	checkPasswordPrivacy(t, d)
}
