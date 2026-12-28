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
	if len(args) == 1 {
		switch args[0] {
		case "plugins":
			return packagePlugins()
		case "files", "acp", "terminal":
			_, err := packagePlugin(args[0])
			return err
		case "servers":
			return packageServers()
		}
	}
	if len(args) == 0 || (args[0] != "app" && args[0] != "core" && args[0] != "desktop") {
		return fmt.Errorf("usage: go run ./packaging {app|core|desktop} [-goos OS] [-goarch ARCH] or go run ./packaging {plugins|files|acp|terminal|servers}")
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
		return t.build("./cmd/apla-core", filepath.Join("dist", t.exe("apla-core")))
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

func (t target) build(pkg, output string) error {
	args := []string{"build", "-trimpath", "-buildvcs=false", "-o", output}
	cgo := "0"
	switch pkg {
	case "./cmd/aplaresearch":
		switch t.goos {
		case "windows":
			args = append(args, "-ldflags=-H=windowsgui")
		case "darwin":
			cgo = "1"
		}
	case "./plugins/terminal":
		if t.goos == "windows" {
			// The visible console is ConPTY. Do not flash a window for every RPC.
			args = append(args, "-ldflags=-s -w -H=windowsgui")
		} else {
			args = append(args, "-ldflags=-s -w")
		}
	case "./plugins/acp":
		args = append(args, "-ldflags=-s -w")
		if t.goos == "darwin" {
			cgo = "1"
		}
	}
	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.arch, "CGO_ENABLED="+cgo)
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
	if err := t.build("./cmd/aplaresearch", filepath.Join(bin, t.exe("AplaResearch"))); err != nil {
		return err
	}
	local := filepath.Join(bin, t.exe("apla-core"))
	if err := t.build("./cmd/apla-core", local); err != nil {
		return err
	}
	for _, arch := range architectures {
		remote := target{"linux", arch}
		if err := remote.build("./cmd/apla-core", filepath.Join(cores, "apla-core-linux-"+arch)); err != nil {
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
