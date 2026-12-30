package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

/* Mirror of the open/onboarding flows in git.rs + repos.rs. */

// ValidateRepo mirrors the activate/open validation in Rust: exists, is a
// Git worktree, is not bare. Returns the canonicalized repository path.
func ValidateRepo(ctx context.Context, path string) (string, *GitError) {
	abs, err := filepath.Abs(path)

	if err != nil {
		abs = path
	}

	if fi, serr := os.Stat(abs); serr != nil || !fi.IsDir() {
		return "", gitErr(ErrCodeRepositoryNotFound, fmt.Sprintf("%s does not exist", abs), nil)
	}

	inTree, _ := RunGit(ctx, abs, "rev-parse", "--is-inside-work-tree")

	if !inTree.Ok() {
		return "", ClassifyGitError(inTree.Stderr, inTree.Exit)
	}

	bare, _ := RunGit(ctx, abs, "rev-parse", "--is-bare-repository")

	if strings.TrimSpace(bare.Stdout) == "true" {
		return "", gitErr(ErrCodeBareRepository, "", nil)
	}

	return abs, nil
}

// OpenRepo = validate + full snapshot (mirror of the `git_open_repo` command).
// opts carries the renderer's snapshot options (graph scope, commit limit).
func OpenRepo(ctx context.Context, path string, opts SnapshotOptions) (*OpenRepoResult, *GitError) {
	abs, gerr := ValidateRepo(ctx, path)

	if gerr != nil {
		return nil, gerr
	}

	snap, gerr := BuildSnapshot(ctx, abs, opts)

	if gerr != nil {
		return nil, gerr
	}

	return &OpenRepoResult{OK: true, Snapshot: snap}, nil
}

type SearchRequestWire struct {
	Path       string   `json:"path"`
	Text       string   `json:"text"`
	Fields     []string `json:"fields,omitempty"`
	Regex      bool     `json:"regex,omitempty"`
	Limit      int      `json:"limit,omitempty"`
	GraphScope string   `json:"graphScope,omitempty"`
}

// Search mirrors the search slice of main.rs: commit hits by message/author/
// sha plus file matches from `git grep -l`.
func Search(ctx context.Context, req SearchRequestWire) (*SearchResults, *GitError) {
	text := strings.TrimSpace(req.Text)
	results := &SearchResults{Commits: []SearchCommitHit{}, Files: []string{}}

	if text == "" {
		return results, nil
	}

	limit := req.Limit

	if limit <= 0 {
		limit = 50
	}

	// Build --grep flags for selected fields (default: message).
	fields := req.Fields

	if len(fields) == 0 {
		fields = []string{"message"}
	}

	hasAuthor, hasMessage, hasSHA := false, false, false

	for _, f := range fields {
		switch f {
		case "author":
			hasAuthor = true

		case "message":
			hasMessage = true

		case "sha":
			hasSHA = true
		}
	}

	if hasSHA && len(text) >= 4 && isHexSha(text) {
		// Prefix search over loaded refs is enough for sha hits.
		res, _ := RunGit(ctx, req.Path, "rev-parse", "--verify", "--end-of-options", text+"^{commit}")

		if sha := strings.TrimSpace(res.Stdout); sha != "" && !strings.ContainsAny(text, "*?[]") {
			results.Commits = append(results.Commits, hitFromLog(ctx, req.Path, sha))
		}
	}

	args := []string{"log", fmt.Sprintf("-n%d", limit), "--format=" + logFormat(), "--all-match"}
	regexMode := "--fixed-strings"

	if req.Regex {
		regexMode = "--extended-regexp"
	}

	args = append(args, regexMode)

	if hasMessage {
		args = append(args, "--grep="+text)
	}

	if graphAll(req.GraphScope) {
		args = append(args, "--all")
	}

	if hasAuthor {
		args = append(args, "--author="+text)
	}

	res, _ := RunGit(ctx, req.Path, args...)

	if res.Ok() {
		authors := NewAuthorRegistry()
		commits := ParseCommits(res.Stdout, authors, LoadRefRegistry(ctx, req.Path))

		for _, c := range commits {
			if len(results.Commits) >= limit {
				break
			}

			results.Commits = append(results.Commits, SearchCommitHit{
				Sha:      c.Sha,
				ShortSha: c.ShortSha,
				Subject:  c.Subject,
				Author:   c.Author.Name,
				Date:     c.Date,
			})
		}
	}

	// File matches (best effort; optional on failure).
	grepArgs := []string{"grep", "-l", regexMode, "--", text}
	gres, _ := RunGit(ctx, req.Path, grepArgs...)

	if gres.Ok() {
		for _, line := range strings.Split(gres.Stdout, "\n") {
			line = strings.TrimSpace(line)

			if line != "" && len(results.Files) < limit {
				results.Files = append(results.Files, line)
			}
		}
	}

	return results, nil
}

func hitFromLog(ctx context.Context, path, sha string) SearchCommitHit {
	res, _ := RunGit(ctx, path, "log", "-1", "--format="+logFormat(), sha)
	authors := NewAuthorRegistry()
	commits := ParseCommits(res.Stdout, authors, nil)

	if len(commits) > 0 {
		c := commits[0]

		return SearchCommitHit{Sha: c.Sha, ShortSha: c.ShortSha, Subject: c.Subject, Author: c.Author.Name, Date: c.Date}
	}

	return SearchCommitHit{Sha: sha}
}

func graphAll(scope string) bool { return scope != "head" }
