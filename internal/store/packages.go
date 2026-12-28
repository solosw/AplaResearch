package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

// Platform identifies the core that selects and launches plugin executables.
const Platform = runtime.GOOS + "-" + runtime.GOARCH

// Windows device names are reserved even with an extension or a space before it.
var windowsDevice = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|(COM|LPT)[1-9¹²³]) *(\.|$)`)

func validWindowsName(name string) bool {
	return !windowsDevice.MatchString(name) && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
		!strings.ContainsAny(name, `<>:"/\|?*`) && strings.IndexFunc(name, func(r rune) bool { return r < 32 }) < 0
}

// Check every declared path, but only open the executable for the running core.
func selectEntry(target string, entry, platform, entries json.RawMessage) (string, error) {
	var paths map[string]string
	if entries != nil {
		if entry != nil || platform != nil {
			return "", errors.New("entries 不能与 entry 或 platform 同时使用")
		}
		if json.Unmarshal(entries, &paths) != nil || len(paths) == 0 {
			return "", errors.New("entries 必须是非空的平台到入口路径映射")
		}
	} else {
		var name, key string
		if json.Unmarshal(entry, &name) != nil || name == "" {
			return "", errors.New("请指定非空的 entry 或 entries")
		}
		if platform == nil {
			key = target // Legacy single-entry package.
		} else if json.Unmarshal(platform, &key) != nil || key == "" {
			return "", errors.New("platform 必须是非空的平台名称")
		}
		paths = map[string]string{key: name}
	}
	for key, name := range paths {
		switch key {
		case "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64":
		default:
			return "", fmt.Errorf("不支持的插件平台 %q", key)
		}
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") {
			return "", fmt.Errorf("invalid entry for %s: %q", key, name)
		}
		if strings.HasPrefix(key, "windows-") {
			for part := range strings.SplitSeq(name, "/") {
				if !validWindowsName(part) {
					return "", fmt.Errorf("Windows 入口包含无效或保留的文件名 %q", part)
				}
			}
			if !strings.EqualFold(filepath.Ext(name), ".exe") {
				return "", fmt.Errorf("%s 入口必须是 .exe 文件: %q", key, name)
			}
		}
	}
	if paths[target] == "" {
		return "", fmt.Errorf("插件不支持当前内核平台 %s", target)
	}
	return paths[target], nil
}

func (s *Store) packageDir() (string, error) {
	if err := directory(s.Root, false); err != nil {
		return "", err
	}
	base := filepath.Join(s.Root, "Plugins")
	return base, directory(base, false)
}

// Compare filesystem identities as well as walking real ancestors. A path on
// macOS can name the same directory with different case or a /var alias.
func rejectNested(path, other string) error {
	target, err := os.Stat(other)
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(fi, target) {
			return errors.New("插件包目录和 Plugins 目录不能互相包含")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func copyPackage(src, dst string) error {
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if runtime.GOOS == "windows" && name != "." && !validWindowsName(d.Name()) {
			return fmt.Errorf("Windows 插件包包含无效或保留的文件名 %q", name)
		}
		local, err := filepath.Localize(name)
		if err != nil {
			return err
		}
		path := filepath.Join(dst, local)
		if d.IsDir() {
			return os.Mkdir(path, 0700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("插件包中不允许链接或特殊文件 %q", name)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		in, err := root.Open(local)
		if err != nil {
			return err
		}
		defer in.Close()
		mode := fs.FileMode(0600)
		if info.Mode()&0111 != 0 {
			mode = 0700
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		return errors.Join(err, out.Close())
	})
}

// Install installs a new package or upgrades an older version, leaving it disabled.
func (s *Store) Install(path string) error { return s.putPackage("", path, nil) }

// InstallWithLock lets the core pin the ID from the staged manifest while
// publishing it. No server or registry lock is held during the copy.
func (s *Store) InstallWithLock(path string, lock func(string) (func(), error)) error {
	return s.putPackage("", path, lock)
}

func (s *Store) Update(id, path string) error {
	if !externalID(id) {
		return fmt.Errorf("invalid plugin ID: %q", id)
	}
	return s.putPackage(id, path, nil)
}

type sameVersionError struct{ id, installed, selected string }

func (e sameVersionError) Error() string {
	return fmt.Sprintf("插件 %s 已安装 %s，所选版本 %s 与其相同，无需重复安装", e.id, e.installed, e.selected)
}

func (sameVersionError) Unwrap() error { return fs.ErrExist }

func packageVersion(version string) string {
	return semver.Canonical("v" + strings.TrimPrefix(version, "v"))
}

func (s *Store) putPackage(id, path string, lock func(string) (func(), error)) error {
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(filepath.Dir(s.Root), path[2:])
	}
	if !filepath.IsAbs(path) {
		return errors.New("请输入内核主机上的插件包绝对路径")
	}
	src := filepath.Clean(path)
	base, err := s.packageDir()
	if err != nil {
		return err
	}
	p, err := readPackage(src, id)
	if err != nil {
		return err
	}
	if err = rejectNested(src, base); err != nil {
		return err
	}
	if err = rejectNested(base, src); err != nil {
		return err
	}

	return s.stagePackage(context.Background(), base, packageChange{update: id != ""}, lock, func(next string) (Plugin, error) {
		if err := copyPackage(src, next); err != nil {
			return Plugin{}, err
		}
		return readPackage(next, p.ID)
	})
}

type packageChange struct {
	update bool // Require an existing installation.
	sync   bool // Preserve remote preferences when upgrading an idle plugin.
	enable bool // Initial preference for a new synced installation only.
}

func (s *Store) stagePackage(ctx context.Context, base string, change packageChange, lock func(string) (func(), error), prepare func(string) (Plugin, error)) error {
	// Only publish a fully copied and revalidated package. Discovery skips the
	// private staging directory, including when another core scans concurrently.
	work, err := os.MkdirTemp(base, ".package-*")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			os.RemoveAll(work)
		}
	}()
	next := filepath.Join(work, "new")
	p, err := prepare(next)
	if err != nil {
		return err
	}
	version := packageVersion(p.Version)
	if version == "" {
		return fmt.Errorf("插件 %s 的 plugin.json 缺少有效的 version 字符串，请填写版本号，例如 1.2.3", p.ID)
	}
	// Match the core's lock order before checking the installed version.
	if lock != nil {
		unlock, err := lock(p.ID)
		if err != nil {
			return err
		}
		defer unlock()
	}
	registry, enabled, err := s.registry(true)
	if err != nil {
		return err
	}
	defer registry.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	dest := filepath.Join(base, p.ID)
	_, err = os.Lstat(dest)
	if !change.update && errors.Is(err, fs.ErrNotExist) {
		// A previously hand-removed package may have left an opt-in behind.
		pin, err := s.lock(".run-"+p.ID, true, true)
		if err != nil {
			return err
		}
		defer pin.Close()
		if enabled[p.ID] {
			delete(enabled, p.ID)
			if err = s.writeEnabled(enabled); err != nil {
				return err
			}
		}
		if err = os.Rename(next, dest); err != nil {
			return err
		}
		if change.sync && change.enable {
			enabled[p.ID] = true
			if err = s.writeEnabled(enabled); err != nil {
				return errors.Join(err, os.Rename(dest, next))
			}
		}
		return nil
	}
	if err != nil {
		return err
	}
	current, err := readPackage(dest, p.ID)
	if err != nil {
		return err
	}
	installed := packageVersion(current.Version)
	if installed == "" {
		if !change.update {
			return fmt.Errorf("插件 %s 的已装版本无法比较，请停用后通过「更新」升级到 %s", p.ID, p.Version)
		}
	} else {
		switch semver.Compare(version, installed) {
		case 0:
			return sameVersionError{p.ID, current.Version, p.Version}
		case -1:
			return fmt.Errorf("插件 %s 已安装 %s，所选版本 %s 更低，不支持降级", p.ID, current.Version, p.Version)
		}
	}
	// Sync never toggles an existing installation. The exclusive run lock
	// still prevents replacement while another core is using the plugin.
	pin, err := s.pinInactive(p.ID, !change.sync && enabled[p.ID])
	if err != nil {
		return err
	}
	defer pin.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanup, err = replacePackage(dest, next, filepath.Join(work, "old"))
	return err
}

// Keep the staging directory if it holds the only copy of the old package.
func replacePackage(dest, next, old string) (cleanup bool, err error) {
	if err = os.Rename(dest, old); err != nil {
		return true, err
	}
	if err = os.Rename(next, dest); err != nil {
		if restore := os.Rename(old, dest); restore != nil {
			return false, fmt.Errorf("恢复失败，原插件保留在 %s: %w", old, errors.Join(err, restore))
		}
		return true, err
	}
	return true, nil
}

func (s *Store) lockInactive(dir, id string, enabled map[string]bool) (*os.File, error) {
	if _, err := readPackage(dir, id); err != nil {
		return nil, err
	}
	return s.pinInactive(id, enabled[id])
}

func (s *Store) pinInactive(id string, mustDisable bool) (*os.File, error) {
	if mustDisable {
		return nil, errors.New("请先停用插件")
	}
	return s.lock(".run-"+id, true, true)
}

// CheckUpdate is only a preflight. Update repeats the checks after download.
func (s *Store) CheckUpdate(id string) error {
	if !externalID(id) {
		return fmt.Errorf("invalid plugin ID: %q", id)
	}
	registry, enabled, err := s.registry(false)
	if err != nil {
		return err
	}
	defer registry.Close()
	base, err := s.packageDir()
	if err != nil {
		return err
	}
	pin, err := s.lockInactive(filepath.Join(base, id), id, enabled)
	if err != nil {
		return err
	}
	return pin.Close()
}

// Uninstall removes only the validated package. Data and logs are independent.
func (s *Store) Uninstall(id string) error {
	if !externalID(id) {
		return fmt.Errorf("invalid plugin ID: %q", id)
	}
	registry, enabled, err := s.registry(true)
	if err != nil {
		return err
	}
	defer registry.Close()
	base, err := s.packageDir()
	if err != nil {
		return err
	}
	pin, err := s.lockInactive(filepath.Join(base, id), id, enabled)
	if err != nil {
		return err
	}
	defer pin.Close()
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(id)
}
