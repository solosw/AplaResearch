package backend

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const historyStart int64 = 1704067200 // 2024-01-01 00:00 UTC

// Deliberately separate author and committer times. fast-import builds long
// histories without hundreds of subprocesses or any dependency on local config.
func historyRepo(t *testing.T, seed func(add func(string, string, int64, string))) string {
	t.Helper()
	dir := t.TempDir()
	mustGit(t, dir, "init", "-q", "-b", "main")
	var input strings.Builder
	seed(func(branch, author string, seconds int64, message string) {
		fmt.Fprintf(&input, "commit refs/heads/%s\nauthor %s %d +0800\ncommitter Bot <bot@example.test> %d -0500\ndata %d\n%s\n\n", branch, author, historyStart-86400, seconds, len(message), message)
	})
	out, err := runGitInput(t.Context(), dir, input.String(), "fast-import", "--quiet")
	if err != nil || !out.Ok() {
		t.Fatal(err, out.Stderr)
	}
	return dir
}

func TestHistoryCombinedFilter(t *testing.T) {
	const alice = "Éric [QA] <alice+dev@example.test>"
	const bob = "Bob <bob@example.test>"
	start, end := historyStart, historyStart+86400
	dir := historyRepo(t, func(add func(string, string, int64, string)) {
		add("main", alice, start, "[fix].* on main")
		add("team/side", alice, start-1, "[fix].* before")
		add("team/side", alice, start, "first\n\nBody [FiX].* here")
		add("team/side", bob, start+5, "[fix].* wrong author")
		add("team/side", alice, start+6, "fix wrong text")
		add("team/side", alice, end-1, "[fix].* last")
		add("team/side", alice, end, "[fix].* after")
		add("team/side", alice, start-2, "[fix].* skewed child")
	})
	mustGit(t, dir, "tag", "team/side", "main")
	if err := os.WriteFile(filepath.Join(dir, "draft"), []byte("unsaved"), 0600); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(mustGit(t, dir, "rev-parse", "HEAD"))
	var r Request
	if err := json.Unmarshal([]byte(`{"command":"git_open_repo","options":{"commitLimit":1,"graphScope":"head","filter":{"author":"éRIC [qa]","branch":"team/side","message":"[FIX].*","since":1704067200,"until":1704153600}}}`), &r); err != nil {
		t.Fatal(err)
	}
	r.Path = dir
	raw, err := Call(t.Context(), dir, r)
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*OpenRepoResult).Snapshot
	if s.Repository.HeadSha != head || s.Repository.CurrentBranch != "main" || len(s.WorkingTree) != 1 || len(s.Branches) != 2 {
		t.Fatalf("filtered repository or status: %+v", s)
	}
	if len(s.Commits) != 1 || s.Commits[0].Subject != "[fix].* last" || s.Commits[0].Date != "2024-01-01T23:59:59.000Z" || *s.Page.Total != 2 || !s.Page.HasMore || *s.Page.OldestSha != s.Commits[0].Sha {
		t.Fatalf("wrong first page: %+v", s)
	}
	var next Request
	if err := json.Unmarshal([]byte(`{"command":"git_commit_page","request":{"limit":1,"skip":1,"graphScope":"head","filter":{"author":"ALICE+DEV@","branch":"team/side","message":"[FIX].*","since":1704067200,"until":1704153600}}}`), &next); err != nil {
		t.Fatal(err)
	}
	next.Path = dir
	next.Request.BeforeSha = *s.Page.OldestSha
	for _, skip := range []*int{intPtr(1), nil} {
		next.Request.Skip = skip
		raw, err := Call(t.Context(), dir, next)
		if err != nil {
			t.Fatal(err)
		}
		p := raw.(*CommitPageResultWire)
		if len(p.Commits) != 1 || p.Commits[0].Subject != "first" || p.Commits[0].Date != "2024-01-01T00:00:00.000Z" || *p.Page.Total != 2 || p.Page.HasMore {
			t.Fatalf("wrong next page: %+v", p)
		}
	}
	r.Command = "git_snapshot"
	r.Options.Filter.Author = "missing"
	raw, err = Call(t.Context(), dir, r)
	if err != nil {
		t.Fatal(err)
	}
	empty := raw.(*WireRepositorySnapshot)
	if empty.Commits == nil || len(empty.Commits) != 0 || *empty.Page.Total != 0 || empty.Page.HasMore || empty.Page.OldestSha != nil || empty.Repository.HeadSha != head {
		t.Fatalf("unexpected empty state: %+v", empty)
	}
	r.Options.Filter = nil
	r.Options.GraphScope = "all"
	r.Options.CommitLimit = nil
	raw, err = Call(t.Context(), dir, r)
	if err != nil {
		t.Fatal(err)
	}
	all := raw.(*WireRepositorySnapshot)
	if len(all.Commits) != 8 || *all.Page.Total != 8 || all.Repository.HeadSha != head || all.Page.HasMore {
		t.Fatalf("clear filter: %+v", all)
	}
	authors, err := Call(t.Context(), dir, Request{Command: "git_authors", Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(authors)
	if string(got) != `{"authors":[{"name":"Bob","email":"bob@example.test"},{"name":"Éric [QA]","email":"alice+dev@example.test"}],"truncated":false}` {
		t.Fatal(string(got))
	}
}

func TestHistoryDeepMatchesAndAuthorLimit(t *testing.T) {
	dir := historyRepo(t, func(add func(string, string, int64, string)) {
		for i := 0; i <= 500; i++ {
			msg := "newer"
			if i < 3 {
				msg = fmt.Sprintf("--grep=old %d", i)
			}
			add("main", fmt.Sprintf("User %03d <u%d@example.test>", i, i), historyStart+int64(i), msg)
		}
	})
	page, err := CommitPage(t.Context(), CommitPageRequestWire{Path: dir, Filter: &HistoryFilter{Message: "--GREP=old"}, Limit: intPtr(2)})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Commits) != 2 || page.Commits[0].Subject != "--grep=old 2" || page.Commits[1].Subject != "--grep=old 1" || *page.Page.Total != 3 || !page.Page.HasMore {
		t.Fatalf("deep results: %+v", page)
	}
	authors, err := historyAuthors(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !authors.Truncated || len(authors.Authors) != 500 || authors.Authors[0].Name != "User 000" || authors.Authors[499].Name != "User 499" {
		t.Fatal("expected first 500 authors in name order")
	}
}

func TestHistoryFilterValidation(t *testing.T) {
	dir := snapshotScopeRepo(t)
	mustGit(t, dir, "tag", "tag-only")
	mustGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	for _, branch := range []string{"--all", "--output=oops", "main..side", "main~1", "main^", "@{-1}", "main\x00", "main\n", " main", "refs/heads/main", "missing", "tag-only", "origin/main"} {
		if _, err := CommitPage(t.Context(), CommitPageRequestWire{Path: dir, Filter: &HistoryFilter{Branch: branch}}); err == nil {
			t.Errorf("accepted branch %q", branch)
		}
	}
	date := historyStart
	for _, filter := range []HistoryFilter{{Since: &date, Until: &date}, {Author: "test\nother"}, {Message: "bad\x00"}, {Message: strings.Repeat("x", 4097)}} {
		if _, err := CommitPage(t.Context(), CommitPageRequestWire{Path: dir, Filter: &filter}); err == nil {
			t.Error("accepted invalid filter")
		}
	}
	if _, err := CommitPage(t.Context(), CommitPageRequestWire{Path: dir, Skip: intPtr(-1)}); err == nil {
		t.Fatal("negative offset")
	}
	if _, err := BuildSnapshot(t.Context(), dir, SnapshotOptions{Scopes: []string{"status"}, Filter: &HistoryFilter{Branch: "gone"}}); err != nil {
		t.Fatal("filter affected status", err)
	}
}

func TestHistoryScopeAndPaging(t *testing.T) {
	dir := historyRepo(t, func(add func(string, string, int64, string)) {
		add("main", "Alice <alice@test>", historyStart, "old")
		add("main", "Alice <alice@test>", historyStart+1, "new")
		add("extra", "Bob <bob@test>", historyStart+2, "separate")
	})
	for _, f := range []*HistoryFilter{nil, {}, {Author: "@test"}} {
		q := CommitPageRequestWire{Path: dir, GraphScope: "head", Limit: intPtr(1), Filter: f}
		for i, subject := range []string{"new", "old"} {
			page, err := CommitPage(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Commits) != 1 || page.Commits[0].Subject != subject || *page.Page.Total != 2 || page.Page.HasMore != (i == 0) {
				t.Fatalf("unexpected page: %+v", page)
			}
			q.BeforeSha = *page.Page.OldestSha
		}
		q.Skip = intPtr(2)
		page, err := CommitPage(t.Context(), q)
		if err != nil || page.Commits == nil || len(page.Commits) != 0 || page.Page.OldestSha != nil || page.Page.HasMore || *page.Page.Total != 2 {
			t.Fatal("past end", page, err)
		}
	}
	if got := snapshotSubjects(t, dir, SnapshotOptions{Filter: &HistoryFilter{Branch: "extra"}}); len(got) != 1 || got[0] != "separate" {
		t.Fatal("branch did not override all", got)
	}
	if got := snapshotSubjects(t, dir, SnapshotOptions{Filter: &HistoryFilter{Author: "1704067200"}}); len(got) != 0 {
		t.Fatal("matched timestamp instead of author", got)
	}
}

func TestHistoryEmptyRepository(t *testing.T) {
	dir := t.TempDir()
	mustGit(t, dir, "init", "-q", "-b", "main")
	authors, err := historyAuthors(t.Context(), dir)
	if err != nil || authors.Truncated || authors.Authors == nil || len(authors.Authors) != 0 {
		t.Fatal(authors, err)
	}
	snap, err := BuildSnapshot(t.Context(), dir, SnapshotOptions{GraphScope: "head", Filter: &HistoryFilter{Message: "foo"}})
	if err != nil || snap.Commits == nil || *snap.Page.Total != 0 || snap.Page.HasMore || snap.Repository.HeadSha != "" {
		t.Fatal(snap, err)
	}
	page, err := CommitPage(t.Context(), CommitPageRequestWire{Path: dir, GraphScope: "head", Filter: &HistoryFilter{Message: "foo"}})
	if err != nil || page.Commits == nil || *page.Page.Total != 0 || page.Page.HasMore {
		t.Fatal(page, err)
	}
}
