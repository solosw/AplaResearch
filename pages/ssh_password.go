package pages

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"aplaresearch/internal/state"
	"aplaresearch/internal/vault"
	"gioui.org/layout"
)

// A display name or plugin sync change does not invalidate authentication.
type sshIdentity struct {
	target, fingerprint, auth, keyPath string
	port                               int
}

func (p sshProfile) identity() sshIdentity {
	return sshIdentity{p.Target, p.Fingerprint, p.Auth, p.KeyPath, p.sshPort()}
}

type sshLogin struct {
	path   string
	secret []byte
}

func (d *Desktop) forgetLogin(id sshIdentity) {
	clear(d.sshLogins[id].secret)
	delete(d.sshLogins, id)
}

type sshVault struct {
	get    func(string) ([]byte, error)
	put    func(string, []byte) error
	remove func(string) error
}

func databasePasswords() sshVault {
	dir, err := prefsDir(true)
	if err != nil {
		return sshVault{}
	}
	path := dir.Name()
	dir.Close()
	return sshVault{
		get:    func(account string) ([]byte, error) { return state.ReadSSHPassword(path, account) },
		put:    func(account string, secret []byte) error { return state.SaveSSHPassword(path, account, secret) },
		remove: func(account string) error { return state.DeleteSSHPassword(path, account) },
	}
}

func (d *Desktop) loginStore(p sshProfile) sshVault {
	if p.Auth == "password" {
		return d.passwords
	}
	return d.vault
}

// Bind each saved login to the verified server identity and a fresh reference.
func (p sshProfile) account() string {
	if p.LoginRef == "" || p.Fingerprint == "" || (p.Auth != "password" && p.Auth != "key") {
		return ""
	}
	return fmt.Sprintf("login:%x", sha256.Sum256(fmt.Appendf(nil, "%q:%d:%q:%q:%q:%q", p.Target, p.sshPort(), p.Fingerprint, p.Auth, p.KeyPath, p.LoginRef)))
}

func (p sshProfile) current() bool {
	dir, err := prefsDir(false)
	if err != nil {
		return false
	}
	defer dir.Close()
	latest, err := readPrefs(dir)
	return err == nil && slices.ContainsFunc(latest.Servers, func(other sshProfile) bool {
		return other.identity() == p.identity() && other.LoginRef == p.LoginRef
	})
}

var errSavedLogin = errors.New("无法读取已保存的 SSH 登录，请重新输入密码或私钥口令。")

func (v sshVault) load(p sshProfile) ([]byte, error) {
	if v.get == nil || p.account() == "" || !p.current() {
		return nil, errSavedLogin
	}
	value, err := v.get(p.account())
	if err != nil || len(value) == 0 || !p.current() {
		clear(value)
		return nil, errSavedLogin
	}
	return value, nil
}

// Generate a fresh reference for each write. A failed or stale settings update
// can then discard its own item without touching another window's login.
func (v sshVault) save(p sshProfile, secret []byte) string {
	p.LoginRef = rand.Text()
	if v.put == nil || p.account() == "" || v.put(p.account(), secret) != nil {
		return ""
	}
	return p.LoginRef
}

func (d *Desktop) removeSSHItem(p sshProfile) {
	account := p.account()
	store := d.loginStore(p)
	if account == "" || store.remove == nil {
		return
	}
	result := make(chan error, 1)
	d.sshRemovals = append(d.sshRemovals, result)
	go func() {
		result <- store.remove(account)
		d.invalidate()
	}()
}

func (d *Desktop) pollSSHRemovals() {
	d.sshRemovals = slices.DeleteFunc(d.sshRemovals, func(done <-chan error) bool {
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, vault.ErrNotFound) {
				d.notify(d.tr("未能删除之前保存的 SSH 登录信息。", "Could not delete the previously saved SSH login."), true)
			}
			return true
		default:
			return false
		}
	})
}

func (d *Desktop) forgetSavedLogin(i int) {
	p := d.prefs.Servers[i]
	d.forgetLogin(p.identity())
	if p.LoginRef == "" && p.KeyPath == "" {
		return
	}
	d.prefs.Servers[i].LoginRef, d.prefs.Servers[i].KeyPath = "", ""
	if d.savePrefs() {
		d.removeSSHItem(p)
	}
}

func (d *Desktop) passwordFields(p sshProfile) []layout.FlexChild {
	s := &d.ssh
	var fields []layout.FlexChild
	if p.Auth == "key" {
		fields = append(fields, fixed(d.field(&s.path, d.tr("私钥文件路径", "Private key file"))), fixed(d.field(s.secret, d.tr("私钥口令（可选）", "Passphrase (optional)"))))
	} else {
		fields = append(fields, fixed(d.field(s.secret, d.tr("登录密码", "Password"))))
	}
	hint := d.tr("登录成功后，密码将以明文保存到本机数据库。能读取数据库或备份的人也能看到密码。", "Passwords are saved in plain text after sign-in. Anyone with access to the local database or a backup can read them.")
	if p.Auth == "key" {
		hint = d.tr("私钥只记录文件路径，口令保存在本机系统凭据库。", "Only the key path is recorded. The passphrase is saved in the system credential store.")
	}
	if d.loginStore(p).put == nil {
		hint = d.tr("无法保存登录信息，仅在本次运行中复用。", "Login storage unavailable. Secrets are kept for this session only.")
	}
	return append(fields, fixed(d.sub(hint)))
}
