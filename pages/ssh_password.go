package pages

import (
	"crypto/sha256"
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
	"gioui.org/widget"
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
	if p.DeviceID != "" {
		// Bind an opaque, per-write keychain item to the exact pinned identity.
		return fmt.Sprintf("device:%x", sha256.Sum256([]byte(account+"\x00"+p.DeviceID)))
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
	device    *sshVault
	legacyGet func(string) (string, error)
	saving    sshProfile // Non-sensitive identity survives a form reset by a concurrent preferences update.
	deleting  map[string]*passwordDeletion
}

func (p *sshPasswords) deviceBackend() sshVault {
	if p.device != nil {
		return *p.device
	}
	return sshVault{available: vault.DeviceAvailable, get: vault.DeviceGet, remove: vault.DeviceDelete,
		prepareWrite: func(account string) (func([]byte) error, error) {
			return func(value []byte) error { return vault.DevicePut(account, value) }, nil
		},
	}
}

func (p *sshPasswords) database() sshVault {
	if p.store != nil {
		return *p.store
	}
	return sshVault{available: true, remove: vault.DeleteStored}
}

// Close also uses this path to discard a pending save before UI adoption.
func (p *sshPasswords) backend() sshVault {
	return p.forProfile(p.saving)
}

func (p *sshPasswords) forProfile(profile sshProfile) sshVault {
	if profile.DeviceID != "" {
		return p.deviceBackend()
	}
	return p.database()
}

func (d *Desktop) useDevice(p sshProfile) bool {
	return p.Auth == "password" && (p.DeviceID != "" || !p.Remember && d.passwords.deviceBackend().available)
}

func (d *Desktop) passwordFields(p sshProfile) []layout.FlexChild {
	s := &d.ssh
	var fields []layout.FlexChild
	check := func(value *widget.Bool, label string) layout.FlexChild {
		return fixed(func(g C) D {
			box := material.CheckBox(d.Theme, value, label)
			box.TextSize = 13
			box.Font = d.textFont(box.Font)
			return box.Layout(g)
		})
	}
	device := d.useDevice(p)
	available := d.passwords.forProfile(p).available
	if p.Remember {
		label := d.tr("更换凭据", "Replace credential")
		if s.manual {
			label = d.tr("使用已存凭据", "Use saved credential")
		} else if device {
			fields = append(fields, fixed(d.sub(d.tr("使用本机系统凭据库中的密码。", "Use the password in this computer’s credential store."))))
		} else {
			fields = append(fields, fixed(d.sub(d.tr("使用应用数据库中加密保存的凭据。", "Use the encrypted credential in the app database."))))
		}
		fields = append(fields, fixed(row(6,
			fixed(d.action("connection.replace", label, false, !d.busy && available, func() {
				d.clearSSHSecrets()
				s.manual, s.remember.Value, s.problem = !s.manual, true, ""
				s.movePassword.Value = false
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
			s.remember.Value = s.importLegacy || device && !p.SkipPassword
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
		if device {
			label = d.tr("保存到本机系统凭据库，下次自动登录", "Save in the system credential store for automatic sign-in")
		}
		if available {
			fields = append(fields, check(&s.remember, label))
		}
		if !s.remember.Value && p.Remember && available {
			fields = append(fields, fixed(d.sub(d.tr("连接成功后将忘记已存凭据。", "The saved credential will be removed after you connect."))))
		}
	}
	if p.Remember && !s.manual && p.Auth == "password" && !device && d.passwords.deviceBackend().available {
		fields = append(fields, check(&s.movePassword, d.tr("连接成功后移至本机系统凭据库，下次自动登录", "Move to the system credential store after connecting for automatic sign-in")))
	}
	if s.remember.Value && !device && d.passwords.store == nil {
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
	d.prefs.Servers[i].SkipPassword = old.Auth == "password" && !remember
	d.prefs.Servers[i].DeviceID = ""
	if remember {
		d.prefs.Servers[i].KeyPath = ""
		d.prefs.Servers[i].DeviceID = d.passwords.saving.DeviceID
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
	return d.tr("无法确认已从本机删除 SSH 凭据。", "Could not confirm SSH credential removal from this computer.")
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
	store := d.passwords.forProfile(old)
	if !old.Remember || account == "" || remembersPassword(d.prefs.Servers, account) {
		return
	}
	if !store.available {
		d.notify(d.passwordCleanupWarning(), true)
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

func (q sshCredentialRequest) checkAccess(messages passwordMessages) error {
	dir, err := prefsDir(false)
	if err != nil {
		return errors.New(messages.config)
	}
	defer dir.Close()
	latest, err := readPrefs(dir)
	if err != nil {
		return errors.New(messages.config)
	}
	if q.legacy != nil {
		if !slices.ContainsFunc(latest.Servers, func(p sshProfile) bool {
			return p.LegacyPassword && !p.Remember && p.Auth == "password" && p.passwordAccount() == q.account
		}) {
			return errors.New(messages.permission)
		}
	} else if !remembersPassword(latest.Servers, q.account) {
		return errors.New(messages.permission)
	}
	return nil
}

func (store sshVault) read(q sshCredentialRequest, messages passwordMessages) ([]byte, error) {
	if err := q.checkAccess(messages); err != nil {
		return nil, err
	}
	if q.legacy != nil {
		password, err := q.legacy(q.account)
		if err != nil || password == "" {
			return nil, errors.New(messages.legacy)
		}
		return []byte(password), nil
	}
	password, err := store.get(q.account)
	if err != nil {
		clear(password)
	}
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
	device, move      bool
	create, read, key bool
	legacy            func(string) (string, error)
}

func (q sshCredentialRequest) prepare(cfg *transport.Config, store sshVault, messages passwordMessages) ([]byte, error) {
	if q.read || q.legacy != nil {
		value, err := store.read(q, messages)
		if err != nil {
			return nil, err
		}
		// The system store may have waited for an OS prompt while another
		// window forgot or replaced this password. Recheck before dialing.
		if q.device || q.legacy != nil {
			if err := q.checkAccess(messages); err != nil {
				clear(value)
				return nil, err
			}
		}
		if q.legacy != nil || q.move {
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
