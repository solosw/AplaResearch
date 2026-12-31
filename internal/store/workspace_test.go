package store

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCreateWorkspaceFolder(t *testing.T) {
	s := openStore(t)
	parent := t.TempDir()
	for _, name := range []string{"", " ", ".", "..", "nested/name", "../escape", "/absolute", "..\\escape", "C:other", "name ", "a\x00b", "a\nb", "\xff"} {
		if _, err := s.CreateWorkspaceFolder(parent, name); err == nil {
			t.Errorf("accepted invalid name %q", name)
		}
	}
	for _, bad := range []string{"", ".", "~", filepath.Join(parent, "missing"), parent + string(filepath.Separator) + ".."} {
		if _, err := s.CreateWorkspaceFolder(bad, "child"); err == nil {
			t.Errorf("accepted invalid parent %q", bad)
		}
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	const name = "新项目 1"
	path, err := s.CreateWorkspaceFolder(parent, name)
	if err != nil || path != filepath.Join(parent, name) {
		t.Fatal(path, err)
	}
	if _, err := s.CreateWorkspaceFolder(parent, name); !os.IsExist(err) {
		t.Fatal("existing folder:", err)
	}
	file := filepath.Join(parent, "existing")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspaceFolder(parent, "existing"); !os.IsExist(err) {
		t.Fatal("existing file:", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatal("file changed", err)
	}
	if current, recent, err := s.Workspaces(); err != nil || current != "" || len(recent) != 0 {
		t.Fatal("creation must not switch a disconnected session", current, recent, err)
	}
	t.Run("symlink", func(t *testing.T) {
		alias := filepath.Join(parent, "alias")
		if err := os.Symlink(path, alias); err != nil {
			t.Skip(err)
		}
		if _, err := s.CreateWorkspaceFolder(parent, "alias"); !os.IsExist(err) {
			t.Fatal("existing symlink:", err)
		}
		if _, err := s.CreateWorkspaceFolder(alias, "child"); err == nil {
			t.Fatal("followed symlink parent")
		}
		if _, err := os.Stat(filepath.Join(path, "child")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})
}

func TestDesktopDefault(t *testing.T) {
	s := openStore(t)
	home := filepath.Dir(s.Root)
	desktop := filepath.Join(home, "Desktop")
	if dir, _, err := s.Browse(""); err != nil || dir != home {
		t.Fatalf("home fallback: %q, %v", dir, err)
	}
	if _, err := os.Stat(desktop); !os.IsNotExist(err) {
		t.Fatal("browse should not create Desktop")
	}
	if err := os.Mkdir(desktop, 0700); err != nil {
		t.Fatal(err)
	}
	if cur, recent, err := s.Workspaces(); err != nil || cur != desktop || !slices.Equal(recent, []string{desktop}) {
		t.Fatal(cur, recent, err)
	}
	if err := s.Workspace("workspace.open", "~"); err != nil {
		t.Fatal(err)
	}
	if cur, recent, err := s.Workspaces(); err != nil || cur != home || !slices.Equal(recent, []string{home, desktop}) {
		t.Fatal(cur, recent, err)
	}
	if err := s.Workspace("workspace.close", ""); err != nil {
		t.Fatal(err)
	}
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if cur, recent, err := s.Workspaces(); err != nil || cur != "" || !slices.Equal(recent, []string{home, desktop}) {
		t.Fatalf("reopened after explicit close: %q %v %v", cur, recent, err)
	}
}

func TestWorkspaceSnapshot(t *testing.T) {
	s := openStore(t)
	home := filepath.Dir(s.Root)
	desktop := filepath.Join(home, "Desktop")
	check := func(want string, paths ...string) {
		t.Helper()
		current, _, opened, err := s.WorkspaceSnapshot()
		if err != nil || current != want || opened == nil || !slices.Equal(opened, paths) {
			t.Fatalf("current=%q opened=%#v err=%v, want %q %v", current, opened, err, want, paths)
		}
	}
	update := func(op, path string) {
		t.Helper()
		if err := s.Workspace(op, path); err != nil {
			t.Fatal(err)
		}
	}
	check("")
	if err := os.Mkdir(desktop, 0700); err != nil {
		t.Fatal(err)
	}
	check(desktop, desktop)
	update("workspace.open", "~")
	update("workspace.open", "~/Desktop/.")
	check(desktop, desktop, home)
	update("workspace.forget", "~")
	check(desktop, desktop, home)
	if got, err := s.ResolveWorkspace(home + "/."); err != nil || got != home {
		t.Fatal(got, err)
	}
	if got, err := s.ResolveWorkspace(""); err != nil || got != "" {
		t.Fatal(got, err)
	}
	update("workspace.close", "~/Desktop")
	check(home, home)
	for _, path := range []string{desktop, "~/Desktop", "relative", t.TempDir()} {
		if got, err := s.ResolveWorkspace(path); err == nil || got != "" {
			t.Fatalf("resolved %q to %q, %v", path, got, err)
		}
	}
	update("workspace.open", desktop)
	update("workspace.close", home)
	check(desktop, desktop)
	update("workspace.open", home)
	update("workspace.close", "")
	check("", desktop)
	update("workspace.close", "")
	check("", desktop)
	update("workspace.close", desktop)
	var err error
	s, err = Open()
	if err != nil {
		t.Fatal(err)
	}
	check("")
}

func TestWorkspaceMigration(t *testing.T) {
	s := openStore(t)
	home := filepath.Dir(s.Root)
	config := filepath.Join(s.Root, "Config", "workspaces.json")
	const legacy = `{"current":"~","recent":["~/.","~","~/AplaResearch"]}`
	write(t, config, legacy)
	cur, recent, opened, err := s.WorkspaceSnapshot()
	if err != nil || cur != home || !slices.Equal(recent, []string{home, s.Root}) || !slices.Equal(opened, []string{home}) {
		t.Fatal(cur, recent, opened, err)
	}
	expectFile(t, config, legacy)
	write(t, config, "{")
	reopened, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Workspace("workspace.open", s.Root); err != nil {
		t.Fatal(err)
	}
	if _, _, opened, err := s.WorkspaceSnapshot(); err != nil || !slices.Equal(opened, []string{home, s.Root}) {
		t.Fatal(opened, err)
	}
	expectFile(t, config, "{")
}

func TestWorkspaceEmptyMigration(t *testing.T) {
	for _, body := range []string{"{}", `{"current":"","recent":["~"]}`} {
		t.Run(body, func(t *testing.T) {
			s := openStore(t)
			if err := os.Mkdir(filepath.Join(filepath.Dir(s.Root), "Desktop"), 0700); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(s.Root, "Config", "workspaces.json"), body)
			cur, _, opened, err := s.WorkspaceSnapshot()
			if err != nil || cur != "" || opened == nil || len(opened) != 0 {
				t.Fatal(cur, opened, err)
			}
		})
	}
}

func TestWorkspaceUnavailableCurrent(t *testing.T) {
	s := openStore(t)
	home := filepath.Dir(s.Root)
	file := filepath.Join(home, "project")
	write(t, file, "file")
	config := filepath.Join(s.Root, "Config", "workspaces.json")
	write(t, config, `{"current":"~/project","recent":["~/project"],"opened":["~","~/.","~/project","~/missing"]}`)
	cur, recent, opened, err := s.WorkspaceSnapshot()
	if err != nil || cur != home || !slices.Equal(recent, []string{file}) || !slices.Equal(opened, []string{home}) {
		t.Fatal(cur, recent, opened, err)
	}
	for _, path := range []string{file, "~/missing"} {
		if got, err := s.ResolveWorkspace(path); err == nil || got != "" {
			t.Fatalf("resolved %q to %q, %v", path, got, err)
		}
	}
}

func TestWorkspaceConcurrentStores(t *testing.T) {
	a := openStore(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 2)
	for i := range 5 {
		p, q := t.TempDir(), t.TempDir()
		go func() { result <- a.Workspace("workspace.open", p) }()
		go func() { result <- b.Workspace("workspace.open", q) }()
		for range 2 {
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		}
		_, _, opened, err := a.WorkspaceSnapshot()
		if err != nil || len(opened) != (i+1)*2 || !slices.Contains(opened, p) || !slices.Contains(opened, q) {
			t.Fatal(opened, err)
		}
	}
}

func TestWorkspaceBrowseBound(t *testing.T) {
	s := openStore(t)
	if _, _, err := s.Browse("/" + strings.Repeat("x", 32768)); err == nil {
		t.Fatal("accepted oversized path")
	}
	// Long parent paths make the response hit the byte cap before the count cap.
	path := t.TempDir()
	for range 3 {
		path = filepath.Join(path, strings.Repeat("p", 220))
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 800 {
		if err := os.Mkdir(filepath.Join(path, fmt.Sprint(i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, folders, err := s.Browse(path); err == nil || len(folders) != 0 {
		t.Fatal("expected size error and no partial result", err, len(folders))
	}
}

func TestWorkspaceLifecycle(t *testing.T) {
	s := openStore(t)
	home := filepath.Dir(s.Root)
	project := filepath.Join(home, "项目 A")
	file := filepath.Join(project, "keep.txt")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want string, recent ...string) {
		t.Helper()
		got, items, err := s.Workspaces()
		if err != nil || got != want || !slices.Equal(items, recent) {
			t.Fatalf("current %q recent %v err %v", got, items, err)
		}
	}
	check("")
	for _, p := range []string{"~/项目 A", "~", project + "/."} {
		if err := s.Workspace("workspace.open", p); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	s, err = Open()
	if err != nil {
		t.Fatal(err)
	}
	check(project, project, home)
	for _, p := range []string{"", ".", file, "~/missing"} {
		if err := s.Workspace("workspace.open", p); err == nil {
			t.Fatalf("accepted %q", p)
		}
	}
	if err := s.Workspace("workspace.invalid", project); err == nil {
		t.Fatal("unknown operation")
	}
	check(project, project, home)
	if err := s.Workspace("workspace.forget", "~/项目 A"); err != nil {
		t.Fatal(err)
	}
	check(project, home)
	if err := s.Workspace("workspace.close", ""); err != nil {
		t.Fatal(err)
	}
	check("", home)
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("project file changed: %s %v", data, err)
	}
	if info, err := os.Stat(filepath.Join(s.Root, "Config", "state.vscdb")); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("unexpected configuration permissions", err)
	}
	if _, err := os.Lstat(filepath.Join(s.Root, "Config", "workspaces.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected legacy workspace file", err)
	}
}

func TestWorkspaceMissingDirectory(t *testing.T) {
	s := openStore(t)
	p := t.TempDir()
	if err := s.Workspace("workspace.open", p); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p, p+"-moved"); err != nil {
		t.Fatal(err)
	}
	cur, recent, err := s.Workspaces()
	if err != nil || cur != "" || !slices.Equal(recent, []string{p}) {
		t.Fatal(cur, recent, err)
	}
	if got, err := s.ResolveWorkspace(p); err == nil || got != "" {
		t.Fatal("resolved missing directory", got, err)
	}
	if err := s.Workspace("workspace.forget", p); err != nil {
		t.Fatal(err)
	}
	if _, recent, err := s.Workspaces(); err != nil || len(recent) != 0 {
		t.Fatal(recent, err)
	}
}

func TestWorkspaceInvalidConfig(t *testing.T) {
	for _, body := range []string{"{", "null", `{"opened":false}`, "symlink"} {
		t.Run(body, func(t *testing.T) {
			s := openStore(t)
			name := filepath.Join(s.Root, "Config", "workspaces.json")
			if body == "symlink" {
				dest := filepath.Join(t.TempDir(), "target")
				if err := os.WriteFile(dest, []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(dest, name); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(name, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.Workspaces(); err == nil {
				t.Fatal("invalid config loaded")
			}
			if err := s.Workspace("workspace.open", "~"); err == nil {
				t.Fatal("invalid config replaced")
			}
			if body != "symlink" {
				expectFile(t, name, body)
				write(t, name, "{}")
				if _, _, err := s.Workspaces(); err != nil {
					t.Fatal("failed to migrate corrected configuration", err)
				}
			}
		})
	}
}

func TestWorkspaceHistoryBound(t *testing.T) {
	s := openStore(t)
	base := t.TempDir()
	for i := range 21 {
		p := filepath.Join(base, fmt.Sprint(i))
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		if err := s.Workspace("workspace.open", p); err != nil {
			t.Fatal(err)
		}
	}
	current, recent, opened, err := s.WorkspaceSnapshot()
	if err != nil || len(recent) != 20 || recent[0] != current || recent[19] != filepath.Join(base, "1") {
		t.Fatal(current, recent, err)
	}
	if len(opened) != 21 || opened[0] != filepath.Join(base, "0") {
		t.Fatal(opened)
	}
}
