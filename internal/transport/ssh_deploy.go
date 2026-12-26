package transport

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

// The login shell only dispatches /bin/sh. The sole variable command argument
// is the lowercase hexadecimal digest calculated from the open local file.
const probeScript = `exec /bin/sh -c '
# apla-probe
set -eu
system=$(uname -s)
machine=$(uname -m)
printf "%s %s\n" "$system" "$machine"
'`

// Recheck the path in every session. Refuse noncanonical homes, links and
// directories another user could modify. Never chmod an existing object.
const coreScript = `exec /bin/sh -c '
set -eu
umask 077
home=${HOME%/}
case "$home" in /?*) ;; *) exit 1 ;; esac
cd -P "$home"
[ "$(pwd -P)" = "$home" ]
uid=$(id -u)
for dir in "$home" "$home/AplaResearch" "$home/AplaResearch/bin"; do
    [ ! -L "$dir" ]
    if [ ! -d "$dir" ]; then
        mkdir "$dir" || [ -d "$dir" ] || exit 1
    fi
    case "$(stat -c "%u:%a" "$dir")" in
        "$uid":7[0145][0145]) ;;
        *) exit 1 ;;
    esac
done
file="$dir/apla-core-$1"
[ ! -L "$file" ]
if [ -e "$file" ]; then
    [ -f "$file" ]
    [ "$(stat -c "%u:%h" "$file")" = "$uid:1" ]
fi
matches() {
    sum=$(sha256sum < "$1") || return 1
    [ "${sum%% *}" = "$2" ]
}
ready() {
    [ -x "$file" ] && [ "$(stat -c %a "$file")" = 700 ] && matches "$file" "$1"
}
`

const checkScript = coreScript + `# apla-check
if ready "$1"; then echo ready; else echo upload; fi
' apla-check `

const uploadScript = coreScript + `# apla-upload
tmp=$(mktemp "$dir/.apla-core.XXXXXXXXXX")
cleanup() { rm -f "$tmp"; }
trap cleanup 0
trap "exit 1" HUP INT TERM
cat > "$tmp"
matches "$tmp" "$1"
chmod 700 "$tmp"
mv -fT "$tmp" "$file"
trap - 0
' apla-upload `

const startScript = coreScript + `# apla-start
ready "$1" || exit 127
exec "$file"
' apla-start `

func bundledCoreDir(exe string) string {
	dir := filepath.Dir(exe)
	contents := filepath.Dir(dir)
	if filepath.Base(dir) == "MacOS" && filepath.Base(contents) == "Contents" && strings.HasSuffix(filepath.Dir(contents), ".app") {
		return filepath.Join(contents, "Resources", "cores")
	}
	return filepath.Join(dir, "cores")
}

func openCore(dir, name string) (*os.File, error) {
	if dir == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		dir = bundledCoreDir(exe)
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("invalid core directory")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("invalid core directory")
	}
	info, err = os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("invalid core file")
	}
	return os.OpenInRoot(dir, name)
}

func deploymentSession(ctx context.Context, client *ssh.Client, command string, input io.Reader, stage string) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", sshStageError(ctx, "SSH 会话创建", "请检查服务器是否允许打开会话", err)
	}
	defer session.Close()
	// Bound untrusted stdout and discard stderr, including paths and login banners.
	var output sshStderr
	session.Stdin, session.Stdout = input, &output
	if err := session.Run(command); err != nil {
		return "", sshStageError(ctx, stage, "请检查远端主目录权限、磁盘空间及 Linux 命令支持", err)
	}
	return string(output), nil
}

func deployCore(ctx context.Context, client *ssh.Client, cfg Config) (string, error) {
	cfg.progress("正在检测远端系统和架构…")
	platform, err := deploymentSession(ctx, client, probeScript, nil, "远端系统探测")
	if err != nil {
		return "", err
	}
	var name string
	switch platform {
	case "Linux x86_64\n", "Linux amd64\n":
		name = "apla-core-linux-amd64"
	case "Linux aarch64\n", "Linux arm64\n":
		name = "apla-core-linux-arm64"
	default:
		return "", errors.New("无法识别或不支持远端系统和架构，仅支持 Linux amd64 和 arm64。")
	}
	cfg.progress("正在校验远端 apla-core…")
	core, err := openCore(cfg.CoreDir, name)
	if err != nil {
		return "", sshStageError(ctx, "读取随包内核 "+name, "请检查桌面应用包是否完整", err)
	}
	defer core.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, core); err != nil {
		return "", sshStageError(ctx, "计算随包内核摘要", "请检查桌面应用包是否完整", err)
	}
	digest := fmt.Sprintf("%x", hash.Sum(nil))
	result, err := deploymentSession(ctx, client, checkScript+digest, nil, "远端 apla-core 校验")
	if err != nil {
		return "", err
	}
	switch result {
	case "ready\n":
		return digest, nil
	case "upload\n":
		cfg.progress("正在上传远端 apla-core…")
		if _, err = core.Seek(0, io.SeekStart); err != nil {
			return "", sshStageError(ctx, "读取随包内核", "请检查桌面应用包是否完整", err)
		}
		_, err = deploymentSession(ctx, client, uploadScript+digest, core, "远端 apla-core 上传或校验")
		return digest, err
	default:
		return "", errors.New("远端 apla-core 校验响应无效，请检查 SSH 会话的标准输出。")
	}
}
