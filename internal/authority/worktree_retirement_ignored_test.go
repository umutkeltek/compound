package authority

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeIgnoredFixtureFiles(t *testing.T, fixture retirementGitFixture, files map[string]string) {
	t.Helper()
	exclude := filepath.Join(fixture.repo, ".git", "info", "exclude")
	patterns := "node_modules/\n.build/\n__pycache__/\n*.o\ndraft.md\n.env" + ".local\nnotes/\nbig.bin\nlink-to-draft\ntarget/\nbuild/\n.venv/\n*.class\nlocked.txt\nenv2/\n"
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte(patterns), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		path := filepath.Join(fixture.worktree, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := retirementGitOutput(t, fixture.worktree, "status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Fatalf("setup: ignored files show as untracked: %q", got)
	}
}

func readIgnoredArchive(t *testing.T, reference string) map[string]string {
	t.Helper()
	path := reference[strings.LastIndex(reference, ":")+1:]
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("ignored archive %s is writable: %v", path, info.Mode())
	}
	if !strings.HasSuffix(filepath.Dir(path), filepath.Join("recovery", "bundles", "sha256")) {
		t.Fatalf("ignored archive %s is not next to the recovery bundles", path)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out := map[string]string{}
	tr := tar.NewReader(file)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeSymlink {
			out[header.Name] = "->" + header.Linkname
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[header.Name] = string(body)
	}
}

func TestApplyWorktreeRetirementArchivesIgnoredDraftsAndSkipsRegenerableOutput(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{
		"draft.md":                          "unsaved draft\n",
		".env" + ".local":                   "TOKEN=local\n",
		"notes/plan.txt":                    "my notes\n",
		"notes/node_modules/dep/index.js":   "regenerable inside a kept folder\n",
		"node_modules/pkg/index.js":         "module.exports = 1\n",
		".build/debug/app":                  "binary\n",
		"src/__pycache__/m.cpython-312.pyc": "bytecode\n",
		"main.o":                            "object\n",
	})
	if err := os.Symlink("draft.md", filepath.Join(fixture.worktree, "link-to-draft")); err != nil {
		t.Fatal(err)
	}
	home, paths, report := authorizedRetirementFixture(t, fixture)
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || result.IgnoredArchive == nil || result.IgnoredArchive.Reference == "" {
		t.Fatalf("result = %+v", result)
	}
	got := readIgnoredArchive(t, result.IgnoredArchive.Reference)
	want := map[string]string{
		"draft.md": "unsaved draft\n", ".env" + ".local": "TOKEN=local\n", "notes/plan.txt": "my notes\n", "link-to-draft": "->draft.md",
	}
	if len(got) != len(want) {
		t.Fatalf("archive holds %v, want %v", got, want)
	}
	for name, body := range want {
		if got[name] != body {
			t.Fatalf("archive %s = %q, want %q (all %v)", name, got[name], body, got)
		}
	}
	if result.IgnoredArchive.Files != 4 || result.IgnoredArchive.RegenerableEntries != 5 || result.IgnoredArchive.RegenerableBytes == 0 {
		t.Fatalf("ignored archive counts = %+v", result.IgnoredArchive)
	}
	if body, err := os.ReadFile(filepath.Join(result.QuarantinePath, "node_modules", "pkg", "index.js")); err != nil || string(body) != "module.exports = 1\n" {
		t.Fatalf("regenerable output left the quarantine early: %q %v", body, err)
	}
}

func TestApplyWorktreeRetirementWithOnlyRegenerableIgnoredFilesStoresNoArchive(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{"node_modules/a/b.js": "x\n", "main.o": "o\n"})
	home, paths, report := authorizedRetirementFixture(t, fixture)
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.IgnoredArchive == nil || result.IgnoredArchive.Reference != "" || result.IgnoredArchive.Files != 0 || result.IgnoredArchive.RegenerableEntries != 2 {
		t.Fatalf("ignored archive = %+v", result.IgnoredArchive)
	}
}

func TestWorktreeRetirementPlanBlocksIgnoredFilesOverArchiveCap(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{"big.bin": strings.Repeat("x", 4096), "node_modules/huge.js": strings.Repeat("y", 1<<16)})
	saved := retirementIgnoredArchiveLimit
	retirementIgnoredArchiveLimit = 1024
	defer func() { retirementIgnoredArchiveLimit = saved }()
	plan, err := BuildWorktreeRetirementPlan(context.Background(), retirementPlanRequest(fixture), WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
		Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Eligible || !retirementPlanBlockedBy(plan, "worktree_ignored_files_over_archive_cap") {
		t.Fatalf("plan eligible=%v reasons=%v", plan.Eligible, plan.BlockReasons)
	}
	retirementIgnoredArchiveLimit = 8192
	plan, err = BuildWorktreeRetirementPlan(context.Background(), retirementPlanRequest(fixture), WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
		Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
	}, time.Now())
	if err != nil || !plan.Eligible {
		t.Fatalf("regenerable bytes counted against the cap: eligible=%v reasons=%v err=%v", plan.Eligible, plan.BlockReasons, err)
	}
}

func TestApplyWorktreeRetirementRefusesIgnoredFilesThatGrewOverCapAndKeepsCheckout(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{"draft.md": "small\n"})
	home, paths, report := authorizedRetirementFixture(t, fixture)
	if err := os.WriteFile(filepath.Join(fixture.worktree, "big.bin"), []byte(strings.Repeat("z", 4096)), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := retirementIgnoredArchiveLimit
	retirementIgnoredArchiveLimit = 1024
	defer func() { retirementIgnoredArchiveLimit = saved }()
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err == nil || result.Status == "completed" || result.RefDeleted {
		t.Fatalf("apply over cap: result=%+v err=%v", result, err)
	}
	assertIgnoredCheckoutKept(t, fixture, map[string]string{"draft.md": "small\n", "big.bin": strings.Repeat("z", 4096)})
}

type ignoredEditDuringArchiveGit struct {
	delegate WorktreeRetirementGit
	path     string
	lists    int
	edited   bool
}

func (g *ignoredEditDuringArchiveGit) Run(ctx context.Context, repo string, args ...string) (string, error) {
	if len(args) > 1 && args[1] == "ls-files" && strings.Contains(repo, "compound-retirement-quarantine") {
		g.lists++
		if g.lists == 2 {
			target := filepath.Join(repo, g.path)
			info, err := os.Stat(target)
			if err != nil {
				return "", err
			}
			if err := os.WriteFile(target, []byte("UNSAVED DRAFT\n"), 0o644); err != nil {
				return "", err
			}
			if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
				return "", err
			}
			after, err := os.Stat(target)
			if err != nil {
				return "", err
			}
			if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
				return "", fmt.Errorf("setup: edit changed size %d->%d or mtime", info.Size(), after.Size())
			}
			g.edited = true
		}
	}
	return g.delegate.Run(ctx, repo, args...)
}

func TestApplyWorktreeRetirementRefusesSameSizeIgnoredEditWithRestoredMtimeDuringArchive(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{"draft.md": "unsaved draft\n"})
	home, paths, report := authorizedRetirementFixture(t, fixture)
	runner := &ignoredEditDuringArchiveGit{delegate: ExecWorktreeRetirementGit{}, path: "draft.md"}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(runner, &records), time.Now())
	if runner.lists < 2 || !runner.edited {
		t.Fatalf("setup: archive listed ignored files %d times, edited=%v", runner.lists, runner.edited)
	}
	if err == nil || result.Status == "completed" || result.RefDeleted {
		t.Fatalf("apply after a hidden edit: result=%+v err=%v", result, err)
	}
	if !strings.Contains(err.Error(), "changed while") {
		t.Fatalf("refusal does not name the change: %v", err)
	}
	assertIgnoredCheckoutKept(t, fixture, map[string]string{"draft.md": "UNSAVED DRAFT\n"})
}

func assertIgnoredCheckoutKept(t *testing.T, fixture retirementGitFixture, files map[string]string) {
	t.Helper()
	for rel, want := range files {
		body, err := os.ReadFile(filepath.Join(fixture.worktree, rel))
		if err != nil || string(body) != want {
			t.Fatalf("checkout lost %s: %q %v", rel, body, err)
		}
	}
	if got := retirementGitOutput(t, fixture.repo, "rev-parse", "--verify", fixture.candidateRef); got != fixture.candidateTip {
		t.Fatalf("candidate ref changed: %s", got)
	}
}

func TestApplyWorktreeRetirementArchivesLookalikeBuildFoldersThatMayHoldWork(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{
		"target/plan.md":     "release plan\n",
		"build/notes.txt":    "handwritten\n",
		".venv/setup.txt":    "my env notes\n",
		"tools/Helper.class": "class bytes\n",
	})
	home, paths, report := authorizedRetirementFixture(t, fixture)
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.IgnoredArchive == nil || result.IgnoredArchive.RegenerableEntries != 0 || result.IgnoredArchive.Files != 4 {
		t.Fatalf("ignored archive = %+v", result.IgnoredArchive)
	}
	got := readIgnoredArchive(t, result.IgnoredArchive.Reference)
	for _, name := range []string{"target/plan.md", "build/notes.txt", ".venv/setup.txt", "tools/Helper.class"} {
		if got[name] == "" {
			t.Fatalf("%s not archived: %v", name, got)
		}
	}
}

func TestWorktreeRetirementPlanBlocksUnreadableIgnoredFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{"locked.txt": "secret\n"})
	locked := filepath.Join(fixture.worktree, "locked.txt")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o644)
	plan, err := BuildWorktreeRetirementPlan(context.Background(), retirementPlanRequest(fixture), WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
		Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Eligible || !retirementPlanBlockedBy(plan, "worktree_ignored_files_unreadable") {
		t.Fatalf("plan eligible=%v reasons=%v", plan.Eligible, plan.BlockReasons)
	}
}

func TestApplyWorktreeRetirementSkipsOnlyStandardPartsOfMarkedPythonVenv(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{
		".venv/pyvenv.cfg":                            "home = /usr/bin\nversion = 3.12.0\n",
		".venv/bin/python3":                           "interpreter\n",
		".venv/lib/python3.12/site-packages/pkg/a.py": "library\n",
		".venv/include/site/x.h":                      "header\n",
		".venv/share/man/x.1":                         "manual\n",
		".venv/notes.md":                              "my notes beside the venv\n",
		".venv/scratch/run.sh":                        "my script\n",
		"env2/pyvenv.cfg":                             "home = /usr/bin\n",
		"env2/lib/x.py":                               "library\n",
	})
	if err := os.Symlink("lib", filepath.Join(fixture.worktree, ".venv", "lib64")); err != nil {
		t.Fatal(err)
	}
	home, paths, report := authorizedRetirementFixture(t, fixture)
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := readIgnoredArchive(t, result.IgnoredArchive.Reference)
	want := map[string]string{".venv/notes.md": "my notes beside the venv\n", ".venv/scratch/run.sh": "my script\n"}
	if len(got) != len(want) {
		t.Fatalf("archive holds %v, want %v", got, want)
	}
	for name, body := range want {
		if got[name] != body {
			t.Fatalf("archive %s = %q, want %q (all %v)", name, got[name], body, got)
		}
	}
	if result.IgnoredArchive.RegenerableEntries != 8 {
		t.Fatalf("ignored archive = %+v, want 8 skipped venv parts", result.IgnoredArchive)
	}
	if body, err := os.ReadFile(filepath.Join(result.QuarantinePath, ".venv", "bin", "python3")); err != nil || string(body) != "interpreter\n" {
		t.Fatalf("venv left the quarantine early: %q %v", body, err)
	}
}

func TestApplyWorktreeRetirementArchivesVenvLookalikeWithoutMarker(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	writeIgnoredFixtureFiles(t, fixture, map[string]string{
		".venv/bin/tool":       "my tool\n",
		".venv/lib/data.csv":   "rows\n",
		".venv/pyvenv.cfg.bak": "not the marker\n",
	})
	home, paths, report := authorizedRetirementFixture(t, fixture)
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := readIgnoredArchive(t, result.IgnoredArchive.Reference)
	if len(got) != 3 || got[".venv/bin/tool"] != "my tool\n" || got[".venv/lib/data.csv"] != "rows\n" || result.IgnoredArchive.RegenerableEntries != 0 {
		t.Fatalf("unmarked .venv not fully archived: %v %+v", got, result.IgnoredArchive)
	}
}
