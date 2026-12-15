package authority

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type retirementGitTemplate struct {
	root         string
	candidateTip string
	mainTip      string
	err          error
}

var (
	retirementGitTemplateOnce  sync.Once
	retirementGitTemplateState retirementGitTemplate
)

func TestMain(m *testing.M) {
	sealRetirementStoredCopy = func(string) (bool, error) { return true, nil }
	retirementStoredCopyIsImmutable = readOnlyStandsInForImmutableFlag
	code := m.Run()
	removeLaunchdFixtureRoot()
	if retirementGitTemplateState.root != "" {
		_ = os.RemoveAll(retirementGitTemplateState.root)
	}
	os.Exit(code)
}

func sharedRetirementGitTemplate(t *testing.T) retirementGitTemplate {
	t.Helper()
	retirementGitTemplateOnce.Do(func() {
		retirementGitTemplateState = buildRetirementGitTemplate()
	})
	if retirementGitTemplateState.err != nil {
		t.Fatal(retirementGitTemplateState.err)
	}
	return retirementGitTemplateState
}

func buildRetirementGitTemplate() retirementGitTemplate {
	var tpl retirementGitTemplate
	root, err := os.MkdirTemp("", "authority-retirement-git-")
	if err != nil {
		tpl.err = err
		return tpl
	}
	tpl.root = root
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		tpl.err = err
		return tpl
	}
	run := func(args ...string) string {
		if tpl.err != nil {
			return ""
		}
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			tpl.err = fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) {
		if tpl.err == nil {
			tpl.err = os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.invalid")
	run("config", "user.name", "Compound Test")
	write("seed.txt", "seed\n")
	run("add", "seed.txt")
	run("commit", "-m", "seed")
	tpl.candidateTip = run("rev-parse", "HEAD")
	run("branch", "candidate", tpl.candidateTip)
	run("worktree", "add", filepath.Join(root, "candidate-worktree"), "candidate")
	write("main.txt", "main\n")
	run("add", "main.txt")
	run("commit", "-m", "main descendant")
	tpl.mainTip = run("rev-parse", "refs/heads/main")
	run("update-ref", "refs/remotes/origin/main", tpl.mainTip)
	return tpl
}

func copyRetirementGitTemplate(t *testing.T, tpl retirementGitTemplate, root string) {
	t.Helper()
	err := filepath.WalkDir(tpl.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(tpl.root, path)
		if err != nil || rel == "." {
			return err
		}
		target := filepath.Join(root, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.Mkdir(target, info.Mode().Perm())
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case d.Type().IsRegular():
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, body, info.Mode().Perm())
		default:
			return fmt.Errorf("unexpected template entry %s (%s)", path, d.Type())
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	fromReal, err := filepath.EvalSymlinks(tpl.root)
	if err != nil {
		t.Fatal(err)
	}
	toReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{filepath.Join("repo", ".git", "worktrees", "candidate-worktree", "gitdir"), filepath.Join("candidate-worktree", ".git")} {
		path := filepath.Join(root, rel)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(strings.ReplaceAll(string(body), fromReal, toReal), tpl.root, root)
		if err := os.WriteFile(path, []byte(text), info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetirementGitFixtureCopiesAreIndependentLinkedRepositories(t *testing.T) {
	first := newRetirementGitFixture(t)
	second := newRetirementGitFixture(t)
	if first.repo == second.repo || first.worktree == second.worktree {
		t.Fatalf("fixtures share paths: %+v %+v", first, second)
	}
	for _, f := range []retirementGitFixture{first, second} {
		if got := retirementGitOutput(t, f.worktree, "rev-parse", "--show-toplevel"); got != f.worktree {
			t.Fatalf("worktree top-level = %q, want %q", got, f.worktree)
		}
		common := retirementGitOutput(t, f.worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if resolved, err := filepath.EvalSymlinks(common); err != nil || resolved != filepath.Join(f.repo, ".git") {
			t.Fatalf("worktree common dir = %q (%v), want %q", common, err, filepath.Join(f.repo, ".git"))
		}
		list := retirementGitOutput(t, f.repo, "worktree", "list", "--porcelain")
		if !strings.Contains(list, "worktree "+f.worktree+"\n") || strings.Contains(list, "prunable") {
			t.Fatalf("worktree list does not name the copied worktree %q:\n%s", f.worktree, list)
		}
		for _, dir := range []string{f.repo, f.worktree} {
			if out, err := exec.Command("git", "-C", dir, "diff-files", "--quiet").CombinedOutput(); err != nil {
				t.Fatalf("fixture %s index is stale without a refresh: %v: %s", dir, err, out)
			}
			if status := retirementGitOutput(t, dir, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
				t.Fatalf("fixture %s is not clean:\n%s", dir, status)
			}
		}
		if got := retirementGitOutput(t, f.repo, "rev-parse", f.candidateRef); got != f.candidateTip {
			t.Fatalf("candidate ref = %q, want %q", got, f.candidateTip)
		}
		if got := retirementGitOutput(t, f.repo, "rev-parse", "refs/remotes/origin/main"); got != f.mainTip {
			t.Fatalf("origin/main = %q, want %q", got, f.mainTip)
		}
		if got := retirementGitOutput(t, f.repo, "rev-parse", "HEAD^"); got != f.candidateTip {
			t.Fatalf("main parent = %q, want candidate tip %q", got, f.candidateTip)
		}
	}
	retirementRunGit(t, first.repo, "worktree", "remove", first.worktree)
	if _, err := os.Stat(second.worktree); err != nil {
		t.Fatalf("removing one copy's worktree touched the other: %v", err)
	}
	if list := retirementGitOutput(t, second.repo, "worktree", "list", "--porcelain"); !strings.Contains(list, "worktree "+second.worktree+"\n") {
		t.Fatalf("second copy lost its worktree:\n%s", list)
	}
}
