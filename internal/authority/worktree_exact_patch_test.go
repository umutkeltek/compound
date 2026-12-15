package authority

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newExactPatchRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	retirementRunGit(t, repo, "init", "-q", "-b", "main")
	retirementRunGit(t, repo, "config", "user.email", "test@example.invalid")
	retirementRunGit(t, repo, "config", "user.name", "Compound Test")
	writeExactPatchFile(t, repo, "file.txt", "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n")
	retirementRunGit(t, repo, "add", "file.txt")
	retirementRunGit(t, repo, "commit", "-q", "-m", "seed")
	return repo
}

func writeExactPatchFile(t *testing.T, repo, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitExactPatchFile(t *testing.T, repo, branch, name, body string) string {
	t.Helper()
	retirementRunGit(t, repo, "switch", "-q", branch)
	writeExactPatchFile(t, repo, name, body)
	retirementRunGit(t, repo, "add", name)
	retirementRunGit(t, repo, "commit", "-q", "-m", "change on "+branch)
	return retirementGitOutput(t, repo, "rev-parse", "HEAD")
}

func TestWorktreeUnlandedCountRefusesWhitespaceOnlyPatchEquivalence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		candidate string
		upstream  string
	}{
		{name: "inner space", candidate: "candidate\n", upstream: "candi date\n"},
		{name: "trailing space on last line", candidate: "candidate \n", upstream: "candidate\n"},
		{name: "indentation", candidate: "\tcandidate\n", upstream: "    candidate\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newExactPatchRepo(t)
			retirementRunGit(t, repo, "branch", "candidate")
			upstream := commitExactPatchFile(t, repo, "main", "change.txt", tc.upstream)
			candidate := commitExactPatchFile(t, repo, "candidate", "change.txt", tc.candidate)
			cherry := retirementGitOutput(t, repo, "cherry", upstream, candidate)
			if !strings.HasPrefix(cherry, "-") {
				t.Fatalf("fixture must fool whitespace-insensitive patch ids: %q", cherry)
			}
			unlanded, landed, err := worktreeUnlandedCount(context.Background(), ExecWorktreeRetirementGit{}, repo, upstream, candidate)
			if err != nil {
				t.Fatal(err)
			}
			if unlanded != 1 || landed != 0 {
				t.Fatalf("whitespace-only twin counted landed: unlanded=%d landed=%d", unlanded, landed)
			}
		})
	}
}

func TestWorktreeUnlandedCountKeepsExactCherryPickOntoSamePreimage(t *testing.T) {
	repo := newExactPatchRepo(t)
	retirementRunGit(t, repo, "branch", "candidate")
	candidate := commitExactPatchFile(t, repo, "candidate", "file.txt", "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nTEN\n")
	commitExactPatchFile(t, repo, "main", "other.txt", "other\n")
	retirementRunGit(t, repo, "cherry-pick", candidate)
	upstream := retirementGitOutput(t, repo, "rev-parse", "HEAD")
	unlanded, landed, err := worktreeUnlandedCount(context.Background(), ExecWorktreeRetirementGit{}, repo, upstream, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if unlanded != 0 || landed != 1 {
		t.Fatalf("exact cherry-pick not counted landed: unlanded=%d landed=%d", unlanded, landed)
	}
}

func TestWorktreeUnlandedCountRefusesCherryPickOntoChangedPreimage(t *testing.T) {
	repo := newExactPatchRepo(t)
	retirementRunGit(t, repo, "branch", "candidate")
	candidate := commitExactPatchFile(t, repo, "candidate", "file.txt", "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nTEN\n")
	commitExactPatchFile(t, repo, "main", "file.txt", "ONE\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n")
	retirementRunGit(t, repo, "cherry-pick", candidate)
	upstream := retirementGitOutput(t, repo, "rev-parse", "HEAD")
	unlanded, landed, err := worktreeUnlandedCount(context.Background(), ExecWorktreeRetirementGit{}, repo, upstream, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if unlanded != 1 || landed != 0 {
		t.Fatalf("cherry-pick onto a different preimage counted landed: unlanded=%d landed=%d", unlanded, landed)
	}
}

func TestWorktreeUnlandedCountRefusesSameEditInAnotherIdenticalBlock(t *testing.T) {
	repo := newExactPatchRepo(t)
	block := "alpha\nbeta\ngamma\nTARGET\ndelta\nepsilon\nzeta\n"
	changed := strings.Replace(block, "TARGET", "CHANGED", 1)
	commitExactPatchFile(t, repo, "main", "blocks.txt", block+block)
	retirementRunGit(t, repo, "branch", "candidate")
	upstream := commitExactPatchFile(t, repo, "main", "blocks.txt", changed+block)
	candidate := commitExactPatchFile(t, repo, "candidate", "blocks.txt", block+changed)
	cherry := retirementGitOutput(t, repo, "cherry", upstream, candidate)
	if !strings.HasPrefix(cherry, "-") {
		t.Fatalf("fixture must fool location-blind patch ids: %q", cherry)
	}
	unlanded, landed, err := worktreeUnlandedCount(context.Background(), ExecWorktreeRetirementGit{}, repo, upstream, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if unlanded != 1 || landed != 0 {
		t.Fatalf("edit of the other identical block counted landed: unlanded=%d landed=%d", unlanded, landed)
	}
}

func TestWorktreeUnlandedCountRefusesUpstreamCommitWithExtraPaths(t *testing.T) {
	repo := newExactPatchRepo(t)
	retirementRunGit(t, repo, "branch", "candidate")
	candidate := commitExactPatchFile(t, repo, "candidate", "change.txt", "candidate\n")
	retirementRunGit(t, repo, "switch", "-q", "main")
	writeExactPatchFile(t, repo, "change.txt", "candidate\n")
	writeExactPatchFile(t, repo, "extra.txt", "extra\n")
	retirementRunGit(t, repo, "add", "change.txt", "extra.txt")
	retirementRunGit(t, repo, "commit", "-q", "-m", "wider change")
	upstream := retirementGitOutput(t, repo, "rev-parse", "HEAD")
	got, err := worktreeInexactLandedCount(context.Background(), ExecWorktreeRetirementGit{}, repo, upstream, candidate, []string{candidate})
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("wider upstream commit accepted as identical patch: inexact=%d", got)
	}
}

func TestVerifyRetirementRecoveryBundlesRequiresFullBundleHoldingTip(t *testing.T) {
	repo := newExactPatchRepo(t)
	base := retirementGitOutput(t, repo, "rev-parse", "HEAD")
	retirementRunGit(t, repo, "branch", "candidate")
	tip := commitExactPatchFile(t, repo, "candidate", "change.txt", "candidate\n")
	commitExactPatchFile(t, repo, "main", "other.txt", "other\n")
	dir := t.TempDir()
	proof := func(name string, build func(string)) WorktreeRetirementRecoveryProof {
		path := filepath.Join(dir, name)
		build(path)
		return WorktreeRetirementRecoveryProof{Kind: "sha256-file", Path: path}
	}
	bundle := func(args ...string) func(string) {
		return func(path string) { retirementRunGit(t, repo, append([]string{"bundle", "create", path}, args...)...) }
	}
	for _, tc := range []struct {
		name  string
		proof WorktreeRetirementRecoveryProof
		want  string
	}{
		{name: "full bundle with tip", proof: proof("full.bundle", bundle("refs/heads/candidate"))},
		{name: "text file", proof: proof("text.bundle", func(path string) {
			if err := os.WriteFile(path, []byte("candidate recovery body"), 0o600); err != nil {
				t.Fatal(err)
			}
		}), want: "is not a git bundle"},
		{name: "wrong extension", proof: proof("full.txt", bundle("refs/heads/candidate")), want: "is not a git bundle"},
		{name: "incremental bundle", proof: proof("thin.bundle", bundle("refs/heads/candidate", "^"+base)), want: "prerequisite"},
		{name: "bundle without tip", proof: proof("main.bundle", bundle("refs/heads/main")), want: "does not hold candidate tip"},
		{name: "filtered bundle", proof: proof("filtered.bundle", bundle("--filter=blob:none", "refs/heads/candidate")), want: "unfiltered"},
		{name: "header only bundle", proof: proof("header.bundle", func(path string) {
			bundle("refs/heads/candidate")(path)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			end := strings.Index(string(data), "\n\n")
			if end < 0 {
				t.Fatal("bundle header end not found")
			}
			if err := os.WriteFile(path, data[:end+2], 0o600); err != nil {
				t.Fatal(err)
			}
			retirementRunGit(t, repo, "bundle", "verify", "--quiet", path)
		}), want: "restore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, repo, []WorktreeRetirementRecoveryProof{tc.proof}, tip)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("valid full bundle refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
		})
	}
}
