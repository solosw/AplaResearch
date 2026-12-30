package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRepositoryDiscovery(t *testing.T) {
	workspace := t.TempDir()
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want ...string) {
		t.Helper()
		got, err := DiscoverRepositories(t.Context(), workspace)
		if err != nil || got.Root != root || got.Repositories == nil || got.Truncated || !slices.Equal(got.Repositories, want) {
			t.Fatalf("discovery: %+v, %v; want %v", got, err, want)
		}
		for _, path := range got.Repositories {
			if p, e := RepositoryPath(workspace, path); e != nil || p != path {
				t.Fatalf("cannot route %s: %q, %v", path, p, e)
			}
		}
	}
	check()
	a, b := filepath.Join(root, "one", "app"), filepath.Join(root, "two", "app")
	nested := filepath.Join(a, "子项目 1")
	for _, dir := range []string{b, a, nested, filepath.Join(root, "node_modules", "ignored"), filepath.Join(a, "target", "ignored"), filepath.Join(a, ".git", "hidden")} {
		mustGit(t, root, "init", "-q", dir)
	}
	check(a, nested, b)
	mustGit(t, root, "init", "-q")
	check(root, a, nested, b)
	sep := string(filepath.Separator)
	for _, path := range []string{"", "one", filepath.Dir(a), a + sep, a + sep + ".." + sep + "app", filepath.Join(a, ".git", "hidden"), setupStageRepo(t), root + "-other"} {
		if _, err := RepositoryPath(workspace, path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if err := checkFile(a, "子项目 1/file.txt"); err == nil {
		t.Fatal("nested repository file accessible from parent")
	}
}

func TestRepositoryDiscoveryLinks(t *testing.T) {
	root := t.TempDir()
	outside := setupStageRepo(t)
	real := filepath.Join(root, "real")
	mustGit(t, root, "init", "-q", real)
	link := func(src, dst string) {
		t.Helper()
		if err := os.Symlink(src, dst); err != nil {
			t.Skip(err)
		}
	}
	link(outside, filepath.Join(root, "outside"))
	if _, err := DiscoverRepositories(t.Context(), filepath.Join(root, "outside")); err == nil {
		t.Fatal("followed workspace link")
	}
	link("real", filepath.Join(root, "internal"))
	link(filepath.Dir(outside), filepath.Join(root, "parent"))
	invalid := []string{"outside", "internal", filepath.Join("parent", filepath.Base(outside))}
	for _, name := range []string{"gitfile", "linked-meta", "fake", "alternate", "linked-objects", "linked-info", "linked-head", "shared"} {
		invalid = append(invalid, name)
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		meta := filepath.Join(dir, ".git")
		switch name {
		case "gitfile":
			if err := os.WriteFile(meta, []byte("gitdir: "+filepath.Join(outside, ".git")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		case "linked-meta":
			link(filepath.Join(outside, ".git"), meta)
		case "fake":
			if err := os.Mkdir(meta, 0700); err != nil {
				t.Fatal(err)
			}
		default:
			mustGit(t, dir, "init", "-q")
			if name == "alternate" || name == "shared" {
				path := filepath.Join(meta, "objects", "info", "alternates")
				if name == "shared" {
					path = filepath.Join(meta, "commondir")
				}
				if err := os.WriteFile(path, []byte(outside), 0600); err != nil {
					t.Fatal(err)
				}
				continue
			}
			part := map[string]string{"linked-head": "HEAD", "linked-objects": "objects", "linked-info": "objects/info"}[name]
			dest := filepath.Join(meta, part)
			if err := os.Rename(dest, dest+"-orig"); err != nil {
				t.Fatal(err)
			}
			link(filepath.Join(outside, ".git", part), dest)
		}
	}
	got, err := DiscoverRepositories(t.Context(), root)
	if err != nil || !slices.Equal(got.Repositories, []string{filepath.Join(got.Root, "real")}) {
		t.Fatalf("unsafe discovery: %+v %v", got, err)
	}
	for _, name := range invalid {
		if _, err := RepositoryPath(root, filepath.Join(got.Root, name)); err == nil {
			t.Errorf("routed %s", name)
		}
	}
	if err := os.Rename(real, real+"-orig"); err != nil {
		t.Fatal(err)
	}
	link(outside, real)
	if _, err := RepositoryPath(root, got.Repositories[0]); err == nil {
		t.Fatal("used stale discovery")
	}
}

func TestRepositoryDiscoveryLimits(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, strings.Repeat("d/", maxRepoDepth+1))
	mustGit(t, root, "init", "-q", deep)
	if list, err := DiscoverRepositories(t.Context(), root); err != nil || len(list.Repositories) != 0 || !list.Truncated {
		t.Fatal(list, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if list, err := DiscoverRepositories(ctx, root); err != nil || !list.Truncated {
		t.Fatal(list, err)
	}
	for i := 0; i <= maxRepositories; i++ {
		meta := filepath.Join(root, fmt.Sprint(i), ".git")
		for _, part := range []string{"refs", "objects"} {
			if err := os.MkdirAll(filepath.Join(meta, part), 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(meta, "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	list, err := DiscoverRepositories(t.Context(), root)
	if err != nil || !list.Truncated || len(list.Repositories) != maxRepositories || !slices.IsSorted(list.Repositories) {
		t.Fatalf("count %d truncated %t: %v", len(list.Repositories), list.Truncated, err)
	}
}
