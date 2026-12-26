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
	if len(args) == 1 && args[0] == "example" {
		return packageDir(filepath.Join("dist", "plugins", "system"), buildExample)
	}
	if len(args) == 0 || (args[0] != "app" && args[0] != "core") {
		return fmt.Errorf("usage: go run ./packaging {app|core} [-goos OS] [-goarch ARCH] or go run ./packaging example")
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
	name := t.goos + "-" + t.arch
	if t.goos == "darwin" {
		name = "AplaResearch.app"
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
	if pkg == "./cmd/aplaresearch" {
		switch t.goos {
		case "windows":
			args = append(args, "-ldflags=-H=windowsgui")
		case "linux":
			cgo = "1"
			args = append(args, "-tags=novulkan")
		case "darwin":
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

func (t target) exampleEntry() string {
	return "bin/" + t.goos + "-" + t.arch + "/" + t.exe("system")
}

func buildExample(dir string) error {
	for _, goos := range systems {
		for _, arch := range architectures {
			t := target{goos, arch}
			path := filepath.Join(dir, t.exampleEntry())
			if err := t.build("./plugins/system", path); err != nil {
				return err
			}
		}
	}
	return copyFile("plugins/system/plugin.json", filepath.Join(dir, "plugin.json"))
}

func copyFile(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0644)
}
