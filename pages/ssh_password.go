package pages

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"aplaresearch/internal/transport"
	"aplaresearch/internal/vault"
	"gioui.org/layout"
	"gioui.org/widget/material"
)

// The target syntax excludes the separators. Host names are case-insensitive,
// but user names and pinned key fingerprints are not.
func (p sshProfile) passwordAccount() string {
	user, host, ok := strings.Cut(p.Target, "@")
	if (p.Auth != "password" && p.Auth != "key") || p.Fingerprint == "" || !ok || user == "" || host == "" {
		return ""
	}
	account := fmt.Sprintf("%s@%s:%d#%s", user, strings.ToLower(host), p.sshPort(), p.Fingerprint)
	if p.Auth == "key" {
		return "key:" + account
	}
	return account
}

type sshVault struct {
	available    bool
	get          func(string) ([]byte, error)
	prepareWrite func(string) (func([]byte) error, error)
	remove       func(string) error
}

type sshPasswords struct {
	writeMu   sync.Mutex
	store     *sshVault
	legacyGet func(string) (string, error)
	saving    sshProfile // Non-sensitive identity survives a form reset by a concurrent preferences update.
	deleting  map[string]*passwordDeletion
}

func (p *sshPasswords) backend() sshVault {
	if p.store != nil {
		return *p.store
	}
	return sshVault{available: true, remove: vault.DeleteStored}
}

func (d *Desktop) passwordFields(p sshProfile) []layout.FlexChild {
	s := &d.ssh
	var fields []layout.FlexChild
	check := func(label string) layout.FlexChild {
		return fixed(func(g C) D {
			box := material.CheckBox(d.Theme, &s.remember, label)
			box.TextSize = 13
			box.Font = d.textFont(box.Font)
			return box.Layout(g)
		})
	}
	if p.Remember {
		label := d.tr("更换凭据", "Replace credential")
		if s.manual {
			label = d.tr("使用已存凭据", "Use saved credential")
		} else {
			fields = append(fields, fixed(d.sub(d.tr("使用应用数据库中加密保存的凭据。", "Use the encrypted credential in the app database."))))
		}
		fields = append(fields, fixed(row(6,
			fixed(d.action("connection.replace", label, false, !d.busy, func() {
				d.clearSSHSecrets()
				s.manual, s.remember.Value, s.problem = !s.manual, true, ""
				d.connectionError = ""
			})),
			fixed(d.action("connection.forget", d.tr("忘记凭据", "Forget credential"), false, !d.busy, func() {
				d.clearSSHSecrets()
				if d.setRemember(s.index, false) {
					s.manual, s.remember.Value, s.problem = true, false, ""
					d.connectionError = ""
				}
			})),
		)))
	} else if p.LegacyPassword && p.Auth == "password" && (vault.Available() || d.passwords.legacyGet != nil) {
		label := d.tr("从旧钥匙串导入", "Import from Keychain")
		if s.importLegacy {
			label = d.tr("改为手动输入", "Enter manually")
		}
		fields = append(fields, fixed(row(0, fixed(d.action("connection.import", label, false, !d.busy, func() {
			d.clearSSHSecrets()
			s.importLegacy = !s.importLegacy
			s.remember.Value = s.importLegacy
			s.problem = ""
		})))))
	}
	if s.importLegacy {
		fields = append(fields, fixed(d.sub(d.tr("连接成功后加密导入，原钥匙串条目保留。", "Import after connecting. The original Keychain item is kept."))))
	} else if !p.Remember || s.manual {
		label := d.tr("加密保存登录密码", "Save encrypted password")
		if p.Auth == "key" {
			label = d.tr("加密保存私钥和口令", "Save encrypted key and passphrase")
			fields = append(fields, fixed(d.field(&s.path, d.tr("私钥文件路径", "Private key file"))), fixed(d.field(s.secret, d.tr("私钥口令（可选）", "Passphrase (optional)"))))
		} else {
			fields = append(fields, fixed(d.field(s.secret, d.tr("登录密码", "Password"))))
		}
		if d.passwords.backend().available {
			fields = append(fields, check(label))
		}
		if !s.remember.Value && p.Remember {
			fields = append(fields, fixed(d.sub(d.tr("连接成功后将忘记已存凭据。", "The saved credential will be removed after you connect."))))
		}
	}
	if s.remember.Value && d.passwords.store == nil {
		if s.createVault {
			fields = append(fields, fixed(d.sub(d.tr("首次保存请设置主密码。忘记后无法恢复已存凭据。", "Create a master password. Lost passwords cannot be recovered."))), fixed(d.field(s.master, d.tr("设置主密码", "Create master password"))), fixed(d.field(s.repeat, d.tr("再次输入主密码", "Confirm master password"))))
		} else {
			fields = append(fields, fixed(d.field(s.master, d.tr("主密码 · 解锁本窗口", "Master password for this window"))))
		}
	}
	return fields
}

func (d *Desktop) setRemember(i int, remember bool) bool {
	old := d.prefs.Servers[i]
	d.prefs.Servers[i].Remember = remember
	d.prefs.Servers[i].LegacyPassword = false
	if remember {
		d.prefs.Servers[i].KeyPath = ""
	}
	if !d.savePrefs() {
		return false
	}
	d.retirePassword(old)
	return true
}

type passwordDeletion struct {
	done   chan struct{}
	failed bool
}

func (d *Desktop) passwordCleanupWarning() string {
	return d.tr("无法确认已从应用数据库删除 SSH 凭据。", "Could not confirm SSH credential removal from the app database.")
}

func remembersPassword(servers []sshProfile, account string) bool {
	return slices.ContainsFunc(servers, func(p sshProfile) bool {
		return p.Remember && p.passwordAccount() == account
	})
}

// A different window may have changed the profile since this job was queued.
// Keep the persisted reference check and deletion together under the same
// lock used by preferences.save. Never hold that lock during authentication.
func (store sshVault) removeUnused(account string) (bool, error) {
	dir, err := prefsDir(false)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	lock, err := tryPrefsLock(dir)
	for i := 0; err == errPrefsBusy && i < 10; i++ {
		time.Sleep(5 * time.Millisecond)
		lock, err = tryPrefsLock(dir)
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	latest, err := readPrefs(dir)
	if err != nil || remembersPassword(latest.Servers, account) {
		return false, err
	}
	if err := store.remove(account); err != nil && !errors.Is(err, vault.ErrNotFound) {
		return false, err
	}
	return true, nil
}

// Called only after committing a profile change. A replacement for the same
// account must wait for this deletion, but the window must never wait for it.
func (d *Desktop) retirePassword(old sshProfile) {
	account := old.passwordAccount()
	store := d.passwords.backend()
	if !old.Remember || account == "" || !store.available || remembersPassword(d.prefs.Servers, account) {
		return
	}
	if d.passwords.deleting == nil {
		d.passwords.deleting = make(map[string]*passwordDeletion)
	}
	job := &passwordDeletion{done: make(chan struct{})}
	d.passwords.deleting[account] = job
	go func() {
		_, err := store.removeUnused(account)
		job.failed = err != nil
		close(job.done)
		d.invalidate()
	}()
}

func (d *Desktop) pollSSHPasswords() {
	for account, job := range d.passwords.deleting {
		select {
		case <-job.done:
			delete(d.passwords.deleting, account)
			if job.failed {
				d.notify(d.passwordCleanupWarning(), true)
			}
		default:
		}
	}
}

type passwordMessages struct {
	config, permission, missing, unavailable, unlock, legacy string
}

func (d *Desktop) passwordMessages() passwordMessages {
	return passwordMessages{
		config:      d.tr("无法核对服务器配置，请手动输入凭据。", "Could not verify server settings. Enter credentials manually."),
		permission:  d.tr("凭据授权已变化，请核对配置或手动输入。", "Access changed. Check the profile or enter credentials manually."),
		missing:     d.tr("没有已存凭据，请手动输入。", "No saved credential. Enter credentials manually."),
		unavailable: d.tr("无法读取加密凭据，请重试或手动输入。", "Cannot read encrypted credential. Retry or enter it manually."),
		unlock:      d.tr("无法解锁凭据，请检查主密码和应用数据库。", "Cannot unlock credentials. Check the master password and database."),
		legacy:      d.tr("无法读取旧钥匙串，请手动输入密码。", "Cannot read the old Keychain item. Enter the password manually."),
	}
}

func (store sshVault) read(account string, messages passwordMessages, legacy func(string) (string, error)) ([]byte, error) {
	// A still-open window may show an opt-in that has since been revoked.
	dir, err := prefsDir(false)
	if err != nil {
		return nil, errors.New(messages.config)
	}
	latest, err := readPrefs(dir)
	dir.Close()
	if err != nil {
		return nil, errors.New(messages.config)
	}
	if legacy != nil {
		if !slices.ContainsFunc(latest.Servers, func(p sshProfile) bool {
			return p.LegacyPassword && !p.Remember && p.Auth == "password" && p.passwordAccount() == account
		}) {
			return nil, errors.New(messages.permission)
		}
		password, err := legacy(account)
		if err != nil || password == "" {
			return nil, errors.New(messages.legacy)
		}
		return []byte(password), nil
	}
	if !remembersPassword(latest.Servers, account) {
		return nil, errors.New(messages.permission)
	}
	password, err := store.get(account)
	if errors.Is(err, vault.ErrNotFound) || err == nil && len(password) == 0 {
		return nil, errors.New(messages.missing)
	}
	if err != nil {
		return nil, errors.New(messages.unavailable)
	}
	return password, nil
}

// A single authenticated record keeps the key and its passphrase together.
type savedSSHKey struct {
	PEM        []byte
	Passphrase string
}

type sshCredentialRequest struct {
	account, master   string
	create, read, key bool
	legacy            func(string) (string, error)
}

func (q sshCredentialRequest) prepare(cfg *transport.Config, store sshVault, messages passwordMessages) ([]byte, error) {
	if q.read || q.legacy != nil {
		value, err := store.read(q.account, messages, q.legacy)
		if err != nil {
			return nil, err
		}
		if q.legacy != nil {
			cfg.Password = string(value)
			return value, nil
		}
		defer clear(value)
		if q.key {
			var key savedSSHKey
			if json.Unmarshal(value, &key) != nil || len(key.PEM) == 0 {
				return nil, errors.New(messages.unavailable)
			}
			cfg.PrivateKey, cfg.Passphrase = key.PEM, key.Passphrase
		} else {
			cfg.Password = string(value)
		}
		return nil, nil
	}
	if !q.key {
		return []byte(cfg.Password), nil
	}
	data, err := transport.ReadPrivateKey(cfg.KeyPath)
	if err != nil {
		return nil, err
	}
	cfg.PrivateKey = data
	return json.Marshal(savedSSHKey{data, cfg.Passphrase})
}
