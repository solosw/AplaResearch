package store

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/testplugin"
)

func TestNativeFormats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry.exe")
	check := func(data []byte, target string, valid bool) {
		t.Helper()
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
		if err := checkNative(path, target); (err == nil) != valid {
			t.Fatalf("%s: expected valid=%v, got %v", target, valid, err)
		}
	}
	for _, system := range []string{"darwin", "linux", "windows"} {
		for arch, other := range map[string]string{"arm64": "amd64", "amd64": "arm64"} {
			target := system + "-" + arch
			data := testplugin.Binary(t, system, arch, "")
			check(data, target, true)
			check(data, system+"-"+other, false)
			check(data[:len(data)/2], target, false)
			bad := bytes.Clone(data)
			le := binary.LittleEndian
			switch system {
			case "darwin":
				le.PutUint32(bad[12:], uint32(macho.TypeDylib))
			case "linux":
				le.PutUint16(bad[16:], uint16(elf.ET_DYN))
				check(bad, target, false)
				le.PutUint16(bad[16:], uint16(elf.ET_REL))
			case "windows":
				off := le.Uint32(data[60:]) + 4
				// A managed assembly still has an executable image and a native stub.
				clr := off + 20 + 112 + pe.IMAGE_DIRECTORY_ENTRY_COM_DESCRIPTOR*8
				le.PutUint32(bad[clr:], 0x2000)
				check(bad, target, false)
				copy(bad, data)
				le.PutUint16(bad[off+18:], le.Uint16(data[off+18:])|pe.IMAGE_FILE_DLL)
			}
			check(bad, target, false)
		}
	}
}

func TestLinuxPIE(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pie")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-buildmode=pie", "-o", path, "../testplugin/testdata")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOOS=linux", "GOARCH=amd64")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build PIE: %v: %s", err, out)
	}
	if err := checkNative(path, "linux-amd64"); err != nil {
		t.Fatal(err)
	}
}

func TestUniversalMachO(t *testing.T) {
	var header bytes.Buffer
	binary.Write(&header, binary.BigEndian, []uint32{macho.MagicFat, 2})
	fat := make([]byte, 16384)
	for _, arch := range []string{"amd64", "arm64"} {
		data := testplugin.Binary(t, "darwin", arch, "")
		binary.Write(&header, binary.BigEndian, []uint32{binary.LittleEndian.Uint32(data[4:]), binary.LittleEndian.Uint32(data[8:]), uint32(len(fat)), uint32(len(data)), 14})
		fat = append(fat, data...)
		fat = append(fat, make([]byte, -len(fat)&16383)...)
	}
	copy(fat, header.Bytes())
	path := filepath.Join(t.TempDir(), "universal")
	if err := os.WriteFile(path, fat, 0700); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"darwin-arm64", "darwin-amd64"} {
		if err := checkNative(path, target); err != nil {
			t.Fatal(err)
		}
	}
	// Change the slice CPU but leave the outer table intact.
	binary.LittleEndian.PutUint32(fat[16384+4:], uint32(macho.CpuArm64))
	if err := os.WriteFile(path, fat, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkNative(path, "darwin-amd64"); err == nil {
		t.Fatal("accepted mismatched Mach-O slice")
	}
}

func TestNonNativeEntry(t *testing.T) {
	s := openStore(t)
	src := externalPackage(t, "demo", "1")
	for _, body := range []string{"#!/bin/sh\nexit 0\n", "#!/usr/bin/env python3\nprint(1)", "#!/usr/bin/env node\nprocess.exit(0)", "MZ", "\x7fELF", "\xcf\xfa\xed\xfe", "binary", ""} {
		write(t, filepath.Join(src, "bin/tool.exe"), body)
		if err := s.Install(src); err == nil || !strings.Contains(err.Error(), Platform) {
			t.Fatalf("install %q: %v", body, err)
		}
	}
}

func TestRecheckInstalledEntry(t *testing.T) {
	s := openStore(t)
	src := externalPackage(t, "demo", "1")
	write(t, filepath.Join(src, "plugin.json"), fmt.Sprintf(`{"id":"demo","name":"Demo","version":"1","entries":{%q:"bin/tool.exe"}}`, Platform))
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.Root, "Plugins/demo/bin/tool.exe"), "#!/bin/sh\nexit 0")
	if ps, err := s.Plugins(); err == nil || len(ps) != 0 {
		t.Fatal("listed replaced entry", ps, err)
	}
	if _, release, err := s.Acquire("demo"); err == nil {
		release()
		t.Fatal("authorized replaced entry")
	}
	if err := s.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("demo", true); err == nil {
		t.Fatal("enabled replaced entry")
	}
}
