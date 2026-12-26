package pages

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"aplaresearch/internal/vault"
	"gioui.org/layout"
	"gioui.org/widget/material"
)

// The target syntax excludes the separators. Host names are case-insensitive,
// but user names and pinned key fingerprints are not.
func (p sshProfile) passwordAccount() string {
	user, host, ok := strings.Cut(p.Target, "@")
	if p.Auth != "password" || p.Fingerprint == "" || !ok || user == "" || host == "" {
		return ""
	}
	return fmt.Sprintf("%s@%s:%d#%s", user, strings.ToLower(host), p.sshPort(), p.Fingerprint)
}

type sshVault struct {
	available bool
	get       func(string) (string, error)
	put       func(string, string) error
	remove    func(string) error
}

type sshPasswords struct {
	store    *sshVault
	saving   sshProfile // Non-sensitive identity survives a form reset by a concurrent preferences update.
	deleting map[string]*passwordDeletion
}

func (p *sshPasswords) backend() sshVault {
	if p.store != nil {
		return *p.store
	}
	return sshVault{vault.Available(), vault.Get, vault.Put, vault.Delete}
}

func (d *Desktop) passwordFields(p sshProfile) []layout.FlexChild {
	s := &d.ssh
	if p.passwordAccount() == "" || !d.passwords.backend().available {
		return []layout.FlexChild{fixed(d.field(s.secret, "登录密码（仅本次使用）"))}
	}
	var fields []layout.FlexChild
	if p.Remember {
		label := "更换密码"
		if s.manual {
			label = "重试已存密码"
		} else {
			fields = append(fields, fixed(d.sub("点击连接时从 macOS 钥匙串读取登录密码。")))
		}
		fields = append(fields, fixed(row(6,
			fixed(d.action("connection.replace", label, false, !d.busy, func() {
				d.clearSSHSecrets()
				s.manual, s.remember.Value, s.problem = !s.manual, true, ""
				d.connectionError = ""
			})),
			fixed(d.action("connection.forget", "忘记密码", false, !d.busy, func() {
				d.clearSSHSecrets()
				if d.setRemember(s.index, false) {
					s.manual, s.remember.Value, s.problem = true, false, ""
					d.connectionError = ""
				}
			})),
		)))
		if !s.manual {
			return fields
		}
	}
	fields = append(fields, fixed(d.field(s.secret, "登录密码")), fixed(func(g C) D {
		check := material.CheckBox(d.Theme, &s.remember, "记住密码（macOS 钥匙串）")
		check.TextSize = 13
		return check.Layout(g)
	}))
	if s.remember.Value {
		fields = append(fields, fixed(d.sub("SSH 登录并成功读取远端内核列表后才会保存密码。")))
	} else if p.Remember {
		fields = append(fields, fixed(d.sub("连接成功后将忘记已存密码。")))
	}
	return fields
}

func (d *Desktop) setRemember(i int, remember bool) bool {
	old := d.prefs.Servers[i]
	d.prefs.Servers[i].Remember = remember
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

const passwordCleanupWarning = "无法确认 SSH 密码已从 macOS 钥匙串删除，请在钥匙串访问中检查。"

func remembersPassword(servers []sshProfile, account string) bool {
	return slices.ContainsFunc(servers, func(p sshProfile) bool {
		return p.Remember && p.passwordAccount() == account
	})
}

// A different window may have changed the profile since this job was queued.
// Keep the persisted reference check and deletion together under the same
// lock used by preferences.save. Never hold that lock while prompting for Put.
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
				d.notify(passwordCleanupWarning, true)
			}
		default:
		}
	}
}

func (store sshVault) read(account string) (string, error) {
	// A still-open window may show an opt-in that has since been revoked.
	dir, err := prefsDir(false)
	if err != nil {
		return "", errors.New("无法核对服务器配置，请手动输入登录密码。")
	}
	latest, err := readPrefs(dir)
	dir.Close()
	if err != nil || !remembersPassword(latest.Servers, account) {
		return "", errors.New("未确认服务器仍允许读取钥匙串，请核对配置或手动输入登录密码。")
	}
	password, err := store.get(account)
	if errors.Is(err, vault.ErrNotFound) || err == nil && password == "" {
		return "", errors.New("钥匙串中没有已存密码，请手动输入登录密码。")
	}
	if err != nil {
		return "", errors.New("无法读取钥匙串，请重试或手动输入登录密码。")
	}
	return password, nil
}
