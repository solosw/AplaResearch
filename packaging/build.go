// Run from the project root: go run ./packaging app [-goos windows -goarch amd64].
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var systems = []string{"darwin", "linux", "windows"}
var architectures = []string{"amd64", "arm64"}

type target struct {
	goos, arch string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// The explicit form also works for plugin IDs matching a built-in command.
	if len(args) == 2 && args[0] == "plugin" {
		_, err := packagePlugin(args[1])
		return err
	}
	if len(args) == 1 {
		switch args[0] {
		case "plugins":
			return packagePlugins()
		case "servers":
			return packageServers()
		case "app", "core", "desktop":
		default:
			_, err := packagePlugin(args[0])
			return err
		}
	}
	if len(args) == 0 || (args[0] != "app" && args[0] != "core" && args[0] != "desktop") {
		return fmt.Errorf("usage: go run ./packaging {app|core|desktop} [-goos OS] [-goarch ARCH] or go run ./packaging {plugins|servers|[plugin] <id>}")
	}
	var t target
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.StringVar(&t.goos, "goos", runtime.GOOS, "target operating system")
	flags.StringVar(&t.arch, "goarch", runtime.GOARCH, "target architecture")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || !slices.Contains(systems, t.goos) || !slices.Contains(architectures, t.arch) {
		return fmt.Errorf("unsupported build arguments: %v", args)
	}
	if args[0] == "core" {
		return t.build("./cmd/apla-core", filepath.Join("dist", t.exe("apla-core")), buildOptions{})
	}
	if t.goos == "linux" {
		return fmt.Errorf("桌面应用目前支持 Windows 和 macOS。构建 Linux 服务端请使用 core")
	}
	name := t.goos + "-" + t.arch
	if t.goos == "darwin" {
		name = "AplaResearch.app"
	}
	if args[0] == "desktop" {
		return buildArchive("desktop", "AplaResearch-"+t.goos+"-"+t.arch, name, t.buildApp)
	}
	return packageDir(filepath.Join("dist", name), t.buildApp)
}

// Stage a clean package so obsolete files never ship and a failed build preserves the old package.
func packageDir(dest string, build func(string) error) error {
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, filepath.Base(dest))
	if err := build(dir); err != nil {
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	return os.Rename(dir, dest)
}

func (t target) exe(name string) string {
	if t.goos == "windows" {
		return name + ".exe"
	}
	return name
}

// Only fixed Go toolchain switches are configurable, never shell commands.
type buildOptions struct {
	Strip        bool              `json:"strip"`
	WindowsGUI   bool              `json:"windowsGUI"`
	CGO          []string          `json:"cgo"`
	AssetsSHA256 map[string]string `json:"assetsSHA256"`
}

func (t target) build(pkg, output string, opts buildOptions) error {
	output, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	args := []string{"build", "-trimpath", "-buildvcs=false", "-o", output}
	var ldflags []string
	if opts.Strip {
		ldflags = append(ldflags, "-s", "-w")
	}
	if opts.WindowsGUI && t.goos == "windows" {
		ldflags = append(ldflags, "-H=windowsgui")
	}
	if len(ldflags) > 0 {
		args = append(args, "-ldflags="+strings.Join(ldflags, " "))
	}
	cgo := "0"
	if slices.Contains(opts.CGO, t.goos) {
		cgo = "1"
	}
	cmd := exec.Command("go", append(args, ".")...)
	cmd.Dir = pkg
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOOS="+t.goos, "GOARCH="+t.arch, "CGO_ENABLED="+cgo)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build %s for %s-%s: %w", pkg, t.goos, t.arch, err)
	}
	return nil
}

func (t target) buildApp(dir string) error {
	bin, cores := dir, filepath.Join(dir, "cores")
	if t.goos == "darwin" {
		bin = filepath.Join(dir, "Contents", "MacOS")
		cores = filepath.Join(dir, "Contents", "Resources", "cores")
	}
	desktop := buildOptions{WindowsGUI: true, CGO: []string{"darwin"}}
	if err := t.build("./cmd/aplaresearch", filepath.Join(bin, t.exe("AplaResearch")), desktop); err != nil {
		return err
	}
	local := filepath.Join(bin, t.exe("apla-core"))
	if err := t.build("./cmd/apla-core", local, buildOptions{}); err != nil {
		return err
	}
	for _, arch := range architectures {
		remote := target{"linux", arch}
		if err := remote.build("./cmd/apla-core", filepath.Join(cores, "apla-core-linux-"+arch), buildOptions{}); err != nil {
			return err
		}
	}
	if err := copyFile("packaging/editor-licenses.txt", filepath.Join(filepath.Dir(cores), "editor-licenses.txt")); err != nil {
		return err
	}
	if t.goos == "windows" {
		return copyFile("packaging/webview2-licenses.txt", filepath.Join(dir, "webview2-licenses.txt"))
	}
	if t.goos == "darwin" {
		if err := copyFile("packaging/Info.plist", filepath.Join(dir, "Contents", "Info.plist")); err != nil {
			return err
		}
		for _, args := range [][]string{
			{"--force", "--sign", "-", local},
			{"--force", "--sign", "-", dir},
			{"--verify", "--strict", dir},
		} {
			cmd := exec.Command("codesign", args...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("codesign %v: %w", args, err)
			}
		}
	}
	return nil
}

func (t target) pluginEntry(name string) string {
	return "bin/" + t.goos + "-" + t.arch + "/" + t.exe(name)
}

func copyFile(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0644)
}
