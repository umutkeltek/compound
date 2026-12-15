package work

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A fresh linked worktree carries no ignored files. Before the fallback, every
// missing ceremony input was silently skipped and the battery went red later on
// gates unrelated to the change (leak scan unarmed, profiles drift, console deps).
func TestCopyProofCeremonyInputsFillsAFreshWorktreeFromTheMainCheckout(t *testing.T) {
	mainRepo, _ := initLandingRepo(t)
	writeLandingFile(t, filepath.Join(mainRepo, ".gitignore"), "docs_private/\n")
	landingGit(t, mainRepo, "add", ".gitignore")
	landingGit(t, mainRepo, "commit", "-m", "ignore private inputs")
	writeCeremonyInput(t, filepath.Join(mainRepo, "docs_private", "leak-tokens.txt"), "main tokens\n")
	writeCeremonyInput(t, filepath.Join(mainRepo, "docs_private", "profiles", "overlay.json"), "main overlay\n")

	worktree := filepath.Join(t.TempDir(), "worktree")
	landingGit(t, mainRepo, "worktree", "add", "--detach", worktree)
	writeCeremonyInput(t, filepath.Join(worktree, "docs_private", "profiles", "overlay.json"), "worktree overlay\n")

	sealed := t.TempDir()
	if _, err := CopyProofCeremonyInputs(context.Background(), worktree, sealed, exec.CommandContext); err != nil {
		t.Fatal(err)
	}
	for relativePath, want := range map[string]string{
		"docs_private/leak-tokens.txt":       "main tokens\n",
		"docs_private/profiles/overlay.json": "worktree overlay\n",
	} {
		got, err := os.ReadFile(filepath.Join(sealed, filepath.FromSlash(relativePath)))
		if err != nil || string(got) != want {
			t.Fatalf("sealed %s = %q (err %v), want %q", relativePath, got, err, want)
		}
	}
	if _, err := os.Lstat(filepath.Join(sealed, "console", "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("an input neither checkout has must stay absent: %v", err)
	}
}

func writeCeremonyInput(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeLandingFile(t, path, body)
}

func TestRefreshProofCeremonyInputAccessFailsClosed(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "input")
		writeCeremonyInput(t, path, "synthetic input\n")
		old := time.Now().Add(-7 * 24 * time.Hour).Truncate(time.Second)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := refreshProofCeremonyInputAccess(ctx, path); !errors.Is(err, context.Canceled) {
			t.Fatalf("refresh error = %v, want context cancellation", err)
		}
		after, err := os.Stat(path)
		if err != nil || !after.ModTime().Equal(before.ModTime()) {
			t.Fatalf("cancelled refresh changed input metadata: %v", err)
		}
	})
	t.Run("missing input", func(t *testing.T) {
		err := refreshProofCeremonyInputAccess(context.Background(), filepath.Join(t.TempDir(), "missing"))
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("refresh error = %v, want missing-input error", err)
		}
	})
}

func TestCopyProofCeremonyInputsLeavesOutPlanLinksThatLeaveThePlanAndNamesEach(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "row.md"), "row\n")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	writeCeremonyInput(t, outside, "mutable outside bytes\n")
	escaping, err := filepath.Rel(filepath.Join(plan, "stage"), outside)
	if err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"notes/inside-goal.md":     "row.md",
		"debug/latest-prompt.md":   outside,
		"stage/tool-goal.md":       escaping,
		"stage/dangling-prompt.md": "missing",
	}
	for name, target := range links {
		link := filepath.Join(plan, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	left, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err != nil {
		t.Fatalf("links that leave docs_private/plan must not stop the proof: %v", err)
	}
	joined := strings.Join(left, "\n")
	for _, name := range []string{"debug/latest-prompt.md", "stage/tool-goal.md", "stage/dangling-prompt.md"} {
		if !strings.Contains(joined, "docs_private/plan/"+name+" -> ") {
			t.Errorf("left-out list %q does not name docs_private/plan/%s", joined, name)
		}
		if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan", filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("sealed copy still holds docs_private/plan/%s: %v", name, err)
		}
	}
	if len(left) != 3 || strings.Contains(joined, "notes/inside-goal.md") {
		t.Fatalf("left-out list = %q, want exactly the three links that leave the plan", left)
	}
	body, err := os.ReadFile(filepath.Join(sealed, "docs_private", "plan", "notes", "inside-goal.md"))
	if err != nil || string(body) != "row\n" {
		t.Fatalf("inside link in sealed copy = %q (err %v), want it kept and resolving", body, err)
	}
	if _, err := os.Lstat(filepath.Join(plan, "debug", "latest-prompt.md")); err != nil {
		t.Fatalf("source link must stay untouched: %v", err)
	}
}

func TestCopyProofCeremonyInputsRefusalNamesEveryLeavingLinkWithItsFix(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	modules := filepath.Join(source, "console", "node_modules")
	writeCeremonyInput(t, filepath.Join(modules, "pkg", "index.js"), "module.exports = 1\n")
	outside := filepath.Join(t.TempDir(), "outside.js")
	writeCeremonyInput(t, outside, "mutable outside bytes\n")
	escaping, err := filepath.Rel(filepath.Join(modules, "b"), outside)
	if err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"a/abs": outside, "b/escape": escaping, "c/ok": "../pkg/index.js"} {
		link := filepath.Join(modules, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	_, err = CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err == nil {
		t.Fatal("a link leaving console/node_modules must still refuse the proof")
	}
	message := err.Error()
	for _, want := range []string{filepath.Join(modules, "a", "abs"), filepath.Join(modules, "b", "escape"), "absolute", "relative path inside"} {
		if !strings.Contains(message, want) {
			t.Errorf("refusal %q does not contain %q", message, want)
		}
	}
	if strings.Contains(message, filepath.Join(modules, "c", "ok")) {
		t.Errorf("refusal %q names a link that stays inside", message)
	}
	if _, err := os.Lstat(filepath.Join(sealed, "console", "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("refused input must not reach the sealed copy: %v", err)
	}
}

func TestCopyProofCeremonyInputsCopiesOnlyThePlanFilesTheProofReads(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	kept := map[string]string{
		"HANDOFF.md":                          "handoff\n",
		"codex-goal-prompt.md":                "goal prompt\n",
		"OPERATING-SYSTEM-ADAPTATION-RULE.md": "rule\n",
		"tools/publish-public-rules.tsv":      "verify\tlabel\tx\n",
		"archive/old-goal.md":                 "old goal\n",
		"deep/a/b/review-prompt.md":           "review prompt\n",
		"packets/2026-12-15-row.md":           "packet\n",
	}
	dropped := []string{
		"reports/run/output.json",
		"reports/run/summary.md",
		"tools/check.py",
		"product-loop/artifacts/goal.png",
		"export-public.tar.gz",
		"CODEX-WORKLOG.md.bak-20261214",
		"stage/row.md",
		"packets/archive/old.md",
		"packets/notes.txt",
	}
	for name, body := range kept {
		writeCeremonyInput(t, filepath.Join(plan, filepath.FromSlash(name)), body)
	}
	for _, name := range dropped {
		writeCeremonyInput(t, filepath.Join(plan, filepath.FromSlash(name)), "unread\n")
	}
	stage := filepath.Join(plan, "stage")
	if err := os.Symlink(t.TempDir(), filepath.Join(stage, "latest-goal.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stage, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stage, 0o755) })
	left, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err != nil {
		t.Fatalf("a read-only plan folder must not stop the proof: %v", err)
	}
	if len(left) != 1 || !strings.Contains(left[0], "docs_private/plan/stage/latest-goal.md -> ") {
		t.Fatalf("left-out list = %q, want the link that leaves the plan", left)
	}
	sealedPlan := filepath.Join(sealed, "docs_private", "plan")
	for name, want := range kept {
		got, err := os.ReadFile(filepath.Join(sealedPlan, filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("sealed %s = %q (err %v), want %q", name, got, err, want)
		}
	}
	var copied []string
	if err := filepath.WalkDir(sealedPlan, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(sealedPlan, path)
		copied = append(copied, filepath.ToSlash(relative))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(copied) != len(kept) {
		t.Fatalf("sealed plan holds %q, want only the %d files the proof reads", copied, len(kept))
	}
	if _, err := os.Lstat(filepath.Join(sealedPlan, "stage")); !os.IsNotExist(err) {
		t.Fatalf("a folder with no selected file reached the sealed copy: %v", err)
	}
}

func TestCopyProofCeremonyInputsRefusesAFolderTheGatesReadThroughALink(t *testing.T) {
	cases := map[string]struct {
		packetDir string
		link      string
		target    string
	}{
		"tools inside the plan":     {link: "tools", target: filepath.Join("shared", "tools")},
		"packets inside the plan":   {link: "packets", target: filepath.Join("shared", "packets")},
		"packets alias of the plan": {link: "packets", target: "."},
		"configured packet folder":  {packetDir: "docs_private/plan/lanes/packets", link: "lanes", target: "shared"},
		"packet named like a file":  {link: "packets/draft.md", target: filepath.Join("..", "shared")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("COMPOUND_PACKET_DIR", tc.packetDir)
			source, sealed, outside := t.TempDir(), t.TempDir(), t.TempDir()
			plan := filepath.Join(source, "docs_private", "plan")
			writeCeremonyInput(t, filepath.Join(plan, "HANDOFF.md"), "handoff\n")
			writeCeremonyInput(t, filepath.Join(plan, "notes", "review-prompt.md"), "prompt\n")
			writeCeremonyInput(t, filepath.Join(plan, "shared", "tools", "publish-public-rules.tsv"), "verify\tlabel\tx\n")
			writeCeremonyInput(t, filepath.Join(plan, "shared", "packets", "row.md"), "row\n")
			writeCeremonyInput(t, filepath.Join(plan, "reports", "run.json"), "{}\n")
			writeCeremonyInput(t, filepath.Join(outside, "row.md"), "outside\n")
			if err := os.MkdirAll(filepath.Join(plan, "packets"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.link == "packets" {
				if err := os.Remove(filepath.Join(plan, "packets")); err != nil {
					t.Fatal(err)
				}
			}
			target := tc.target
			if target == "OUTSIDE" {
				target = outside
			}
			if err := os.Symlink(target, filepath.Join(plan, filepath.FromSlash(tc.link))); err != nil {
				t.Fatal(err)
			}
			_, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
			if !errors.Is(err, errProofCeremonyFolderLink) || !strings.Contains(err.Error(), tc.link) {
				t.Fatalf("copy error = %v, want a refusal that names %s", err, tc.link)
			}
			if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan")); !os.IsNotExist(err) {
				t.Fatalf("a refused plan reached the sealed copy: %v", err)
			}
			roots := slices.Clone(ProofCeremonyOwnedIgnoredInputs)
			slices.Sort(roots)
			if _, _, err := remoteProofManifest(context.Background(), source, roots, exec.CommandContext); !errors.Is(err, errProofCeremonyFolderLink) {
				t.Fatalf("reservation error = %v, want the same refusal as the copy", err)
			}
		})
	}
}

func TestCopyProofCeremonyInputsRefusesASelectedSpecialFile(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	if err := os.MkdirAll(filepath.Join(plan, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(plan, "notes", "review-prompt.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("copy error = %v, want a refusal of the selected special file", err)
	}
}

func TestProofCeremonyLinkLeavesNamesALinkThroughAnotherLink(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := proofCeremonyLinkLeaves(resolved, filepath.Join(root, "a"), "b"); got != "resolves outside the input through another link" {
		t.Fatalf("reason = %q", got)
	}
	if got := proofCeremonyLinkLeaves(resolved, filepath.Join(root, "x"), "../outside"); got != "target does not resolve" {
		t.Fatalf("reason = %q", got)
	}
}

func TestCopyProofCeremonyInputsCopiesTheConfiguredPacketFolder(t *testing.T) {
	for _, configured := range []string{"", "docs_private/plan/custom-packets", "DOCS_PRIVATE/PLAN/custom-packets"} {
		t.Run("packet dir "+configured, func(t *testing.T) {
			t.Setenv("COMPOUND_PACKET_DIR", configured)
			source, sealed := t.TempDir(), t.TempDir()
			plan := filepath.Join(source, "docs_private", "plan")
			writeCeremonyInput(t, filepath.Join(plan, "custom-packets", "lane.md"), "lane\n")
			if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(filepath.Join(sealed, "docs_private", "plan", "custom-packets", "lane.md"))
			if copied := err == nil; copied != (configured != "") {
				t.Fatalf("custom packet copied = %v (err %v) with COMPOUND_PACKET_DIR=%q", copied, err, configured)
			}
		})
	}
}

func TestCopyProofCeremonyInputsRefusesASourceSwappedOutsideThePlan(t *testing.T) {
	for _, swap := range []string{"folder", "file"} {
		t.Run(swap, func(t *testing.T) {
			source, sealed, outside := t.TempDir(), t.TempDir(), t.TempDir()
			plan := filepath.Join(source, "docs_private", "plan")
			writeCeremonyInput(t, filepath.Join(plan, "swap", "review-goal.md"), "inside\n")
			writeCeremonyInput(t, filepath.Join(outside, "review-goal.md"), "outside secret\n")
			swapped := false
			proofCeremonyBeforeOpen = func(relative string) {
				if swapped || relative != "swap/review-goal.md" {
					return
				}
				swapped = true
				from, to := filepath.Join(plan, "swap"), outside
				if swap == "file" {
					from, to = filepath.Join(plan, "swap", "review-goal.md"), filepath.Join(outside, "review-goal.md")
				}
				if err := os.Rename(from, from+".moved"); err != nil {
					t.Error(err)
				}
				if err := os.Symlink(to, from); err != nil {
					t.Error(err)
				}
			}
			t.Cleanup(func() { proofCeremonyBeforeOpen = func(string) {} })
			_, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
			if !swapped {
				t.Fatal("the swap never ran")
			}
			if err == nil {
				t.Fatal("a source swapped to a path outside the plan was accepted")
			}
			got, _ := os.ReadFile(filepath.Join(sealed, "docs_private", "plan", "swap", "review-goal.md"))
			if strings.Contains(string(got), "outside secret") {
				t.Fatal("bytes from outside the plan reached the sealed copy")
			}
		})
	}
}

func TestRemoteProofManifestOfTheSealedPlanMatchesTheReservation(t *testing.T) {
	cases := map[string]struct {
		links map[string]string
		want  []string
	}{
		"selected files": {
			links: map[string]string{
				"notes/latest-goal.md": "OUTSIDE",
				"notes/same-prompt.md": "review-prompt.md",
				"notes/alias-goal.md":  "../mirror/review-prompt.md",
				"top-goal.md":          "reports/../notes/review-prompt.md",
				"mirror":               "notes",
				"notes/gone-goal.md":   "missing.md",
				"lanes":                "OUTSIDE",
			},
			want: []string{
				"docs_private/plan/HANDOFF.md file",
				"docs_private/plan/notes directory",
				"docs_private/plan/notes/alias-goal.md file",
				"docs_private/plan/notes/review-prompt.md file",
				"docs_private/plan/notes/same-prompt.md file",
				"docs_private/plan/packets directory",
				"docs_private/plan/packets/row.md file",
				"docs_private/plan/top-goal.md file",
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			source, sealed, outside := t.TempDir(), t.TempDir(), t.TempDir()
			plan := filepath.Join(source, "docs_private", "plan")
			writeCeremonyInput(t, filepath.Join(plan, "HANDOFF.md"), "handoff\n")
			writeCeremonyInput(t, filepath.Join(plan, "notes", "review-prompt.md"), "prompt\n")
			writeCeremonyInput(t, filepath.Join(plan, "reports", "big.json"), "{}\n")
			writeCeremonyInput(t, filepath.Join(outside, "lane-goal.md"), "outside\n")
			writeCeremonyInput(t, filepath.Join(plan, "packets", "row.md"), "row\n")
			for link, target := range tc.links {
				if target == "OUTSIDE" {
					target = filepath.Join(outside, "lane-goal.md")
				}
				if err := os.Symlink(target, filepath.Join(plan, filepath.FromSlash(link))); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err != nil {
				t.Fatal(err)
			}
			roots := slices.Clone(ProofCeremonyOwnedIgnoredInputs)
			slices.Sort(roots)
			reserved, _, err := remoteProofManifest(context.Background(), source, roots, exec.CommandContext)
			if err != nil {
				t.Fatalf("reserve manifest: %v", err)
			}
			archived, _, err := remoteProofManifest(context.Background(), sealed, roots, exec.CommandContext)
			if err != nil {
				t.Fatalf("sealed manifest: %v", err)
			}
			if !reflect.DeepEqual(reserved, archived) {
				t.Fatalf("sealed manifest differs from the reservation:\nreserved %+v\nsealed   %+v", reserved, archived)
			}
			var plans []string
			for _, entry := range reserved {
				if strings.HasPrefix(entry.Path, "docs_private/plan/") {
					plans = append(plans, entry.Path+" "+entry.Kind)
				}
			}
			if !reflect.DeepEqual(plans, tc.want) {
				t.Fatalf("reserved plan entries = %q, want %q", plans, tc.want)
			}
		})
	}
}

func TestCopyProofCeremonyInputsKeepsWhatTheGoalPromptScanSees(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "lane-goal.md"), "## goal lanes\n")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "draft.txt"), "## goal lanes\n")
	writeCeremonyInput(t, filepath.Join(plan, "folder", "unread.json"), "{}\n")
	for name, target := range map[string]string{
		"mirror":                "notes",
		"notes/same-goal.md":    "lane-goal.md",
		"notes/text-goal.md":    "draft.txt",
		"alias-goal.md":         "mirror/lane-goal.md",
		"dotdot-goal.md":        "folder/../notes/lane-goal.md",
		"notes/missing-goal.md": "gone.md",
	} {
		if err := os.Symlink(target, filepath.Join(plan, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err != nil {
		t.Fatal(err)
	}
	scan := func(planDir string) []string {
		var found []string
		err := filepath.WalkDir(planDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") || !strings.Contains(filepath.Base(path), "goal") {
				return err
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			relative, _ := filepath.Rel(planDir, path)
			found = append(found, filepath.ToSlash(relative)+" "+string(body))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	want, got := scan(plan), scan(filepath.Join(sealed, "docs_private", "plan"))
	if len(want) != 5 || !reflect.DeepEqual(got, want) {
		t.Fatalf("goal scan of the sealed copy = %q, want the five readable notes of the source scan %q", got, want)
	}
}

func TestCopyProofCeremonyInputsRefusesAPlanRootThatIsALink(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	writeCeremonyInput(t, filepath.Join(source, "elsewhere", "HANDOFF.md"), "outside\n")
	if err := os.MkdirAll(filepath.Join(source, "docs_private"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{filepath.Join(source, "elsewhere"), filepath.Join("..", "elsewhere")} {
		if err := os.Remove(filepath.Join(source, "docs_private", "plan")); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(source, "docs_private", "plan")); err != nil {
			t.Fatal(err)
		}
		if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err == nil {
			t.Fatalf("a plan root that is a link to %s was accepted", target)
		}
		if _, err := os.Stat(filepath.Join(sealed, "docs_private", "plan", "HANDOFF.md")); !os.IsNotExist(err) {
			t.Fatalf("a plan root that is a link reached the sealed copy: %v", err)
		}
	}
}

func TestRemoteProofArchiveOfTheSealedPlanMatchesTheSourceReservation(t *testing.T) {
	source, outside := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "HANDOFF.md"), "handoff\n")
	writeCeremonyInput(t, filepath.Join(plan, "tools", "publish-public-rules.tsv"), "verify\tlabel\tx\n")
	writeCeremonyInput(t, filepath.Join(plan, "reports", "big.json"), "{}\n")
	writeCeremonyInput(t, filepath.Join(outside, "lane-goal.md"), "outside\n")
	for name, target := range map[string]string{
		"stage-goal.md":     filepath.Join(outside, "lane-goal.md"),
		"reports/loop":      "..",
		"reports/x-goal.md": "big.json",
	} {
		if err := os.Symlink(target, filepath.Join(plan, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	sealed := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", sealed}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("config", "user.name", "Synthetic Proof")
	git("config", "user.email", "proof@example.invalid")
	if err := os.WriteFile(filepath.Join(sealed, ".gitignore"), []byte("docs_private/\nconsole/node_modules/\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".gitignore")
	git("commit", "-qm", "synthetic source")
	if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err != nil {
		t.Fatal(err)
	}
	request := RemoteProofRequest{HeadSHA: git("rev-parse", "HEAD"), SourceTree: git("rev-parse", "HEAD^{tree}"), InputRoots: slices.Clone(ProofCeremonyOwnedIgnoredInputs)}
	slices.Sort(request.InputRoots)
	var err error
	request.Inputs, _, err = remoteProofManifest(context.Background(), source, request.InputRoots, exec.CommandContext)
	if err != nil {
		t.Fatalf("reserve from the source plan: %v", err)
	}
	archive, cleanup, _, _, err := remoteProofArchive(context.Background(), sealed, request, exec.CommandContext)
	if err != nil {
		t.Fatalf("archive the sealed plan against the source reservation: %v", err)
	}
	defer cleanup()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var members []string
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(h.Name, "inputs/docs_private/plan/") {
			if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
				t.Fatalf("archived plan member %s has type %q, want only files and folders", h.Name, h.Typeflag)
			}
			members = append(members, strings.TrimPrefix(h.Name, "inputs/docs_private/plan/")+" "+h.Linkname)
		}
	}
	slices.Sort(members)
	want := []string{
		" ",
		"HANDOFF.md ",
		"reports/ ",
		"reports/x-goal.md ",
		"tools/ ",
		"tools/publish-public-rules.tsv ",
	}
	if !reflect.DeepEqual(members, want) {
		t.Fatalf("archived plan members = %q, want %q", members, want)
	}
}

func TestCopyProofCeremonyInputsRefusesAPlanReachedThroughALinkedParent(t *testing.T) {
	source, sealed, outside := t.TempDir(), t.TempDir(), t.TempDir()
	writeCeremonyInput(t, filepath.Join(outside, "plan", "HANDOFF.md"), "outside secret\n")
	if err := os.Symlink(outside, filepath.Join(source, "docs_private")); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err == nil {
		t.Fatal("a plan reached through a parent link that leaves the checkout was accepted")
	}
	roots := slices.Clone(ProofCeremonyOwnedIgnoredInputs)
	slices.Sort(roots)
	if _, _, err := remoteProofManifest(context.Background(), source, roots, exec.CommandContext); err == nil {
		t.Fatal("the remote reservation accepted a plan reached through a parent link that leaves the checkout")
	}
	got, _ := os.ReadFile(filepath.Join(sealed, "docs_private", "plan", "HANDOFF.md"))
	if strings.Contains(string(got), "outside secret") {
		t.Fatal("bytes from outside the checkout reached the sealed copy")
	}
}

func TestCopyProofCeremonyInputsSelectsNamesInAnyCase(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	for _, name := range []string{"codex-goal-prompt.MD", "OPERATING-SYSTEM-ADAPTATION-RULE.Md", "Tools/Publish-Public-Rules.TSV", "Packets/Row.MD"} {
		writeCeremonyInput(t, filepath.Join(plan, filepath.FromSlash(name)), name+"\n")
	}
	if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex-goal-prompt.MD", "OPERATING-SYSTEM-ADAPTATION-RULE.Md", "Tools/Publish-Public-Rules.TSV", "Packets/Row.MD"} {
		got, err := os.ReadFile(filepath.Join(sealed, "docs_private", "plan", filepath.FromSlash(name)))
		if err != nil || string(got) != name+"\n" {
			t.Fatalf("sealed %s = %q (err %v), want it copied whatever its case", name, got, err)
		}
	}
}

func TestCopyProofCeremonyInputsKeepsWhatTheWorkbenchPacketReaderSees(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "packets", "row.md"), "# Row packet\n\nStatus: offered\n")
	writeCeremonyInput(t, filepath.Join(plan, "packets", "untitled.md"), "no title here\n")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "a.txt"), "x\n")
	writeCeremonyInput(t, filepath.Join(plan, "reports", "big.json"), "{}\n")
	if err := os.Symlink("row.md", filepath.Join(plan, "packets", "same.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext); err != nil {
		t.Fatal(err)
	}
	sealedPlan := filepath.Join(sealed, "docs_private", "plan")
	want, err := OfferedPackets(filepath.Join(plan, "packets"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := OfferedPackets(filepath.Join(sealedPlan, "packets"))
	if err != nil {
		t.Fatal(err)
	}
	if want.Counts.Total != 3 || !reflect.DeepEqual(got.Counts, want.Counts) || len(got.Warnings) != len(want.Warnings) || len(got.Items) != len(want.Items) {
		t.Fatalf("sealed packet surface counts %+v warnings %q, want the source surface %+v warnings %q", got.Counts, got.Warnings, want.Counts, want.Warnings)
	}
}

func sealAndCompareReservation(t *testing.T, source, sealed string) []string {
	t.Helper()
	left, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	roots := slices.Clone(ProofCeremonyOwnedIgnoredInputs)
	slices.Sort(roots)
	reserved, _, err := remoteProofManifest(context.Background(), source, roots, exec.CommandContext)
	if err != nil {
		t.Fatalf("reserve manifest: %v", err)
	}
	archived, _, err := remoteProofManifest(context.Background(), sealed, roots, exec.CommandContext)
	if err != nil {
		t.Fatalf("sealed manifest: %v", err)
	}
	if !reflect.DeepEqual(reserved, archived) {
		t.Fatalf("sealed manifest differs from the reservation:\nreserved %+v\nsealed   %+v", reserved, archived)
	}
	return left
}

func TestCopyProofCeremonyInputsCopiesALinkThatClimbsOutAndBackIntoThePlan(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "draft.txt"), "## goal lanes\n")
	if err := os.Symlink(filepath.Join("..", "plan", "notes", "draft.txt"), filepath.Join(plan, "review-goal.md")); err != nil {
		t.Fatal(err)
	}
	if left := sealAndCompareReservation(t, source, sealed); len(left) != 0 {
		t.Fatalf("left-out list = %q, want the in-plan link copied", left)
	}
	sealedGoal := filepath.Join(sealed, "docs_private", "plan", "review-goal.md")
	info, err := os.Lstat(sealedGoal)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("sealed review-goal.md = %v (err %v), want a regular file", info, err)
	}
	if body, err := os.ReadFile(sealedGoal); err != nil || string(body) != "## goal lanes\n" {
		t.Fatalf("sealed review-goal.md = %q (err %v), want the bytes the link names", body, err)
	}
}

func TestCopyProofCeremonyInputsKeepsEmptyFoldersTheGatesRead(t *testing.T) {
	t.Setenv("COMPOUND_PACKET_DIR", "docs_private/plan/lanes/custom-packets")
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	for _, dir := range []string{"packets", "tools", "lanes/custom-packets"} {
		if err := os.MkdirAll(filepath.Join(plan, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeCeremonyInput(t, filepath.Join(plan, "packets", "notes.txt"), "x\n")
	sealAndCompareReservation(t, source, sealed)
	for _, dir := range []string{"packets", "tools", "lanes/custom-packets"} {
		if info, err := os.Stat(filepath.Join(sealed, "docs_private", "plan", filepath.FromSlash(dir))); err != nil || !info.IsDir() {
			t.Fatalf("sealed %s = %v (err %v), want the folder kept even with no selected file", dir, info, err)
		}
	}
}

func TestCopyProofCeremonyInputsLeavesOutAGoalNoteThatLinksToAFolder(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "shared", "a.txt"), "x\n")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "keep.txt"), "x\n")
	for name, target := range map[string]string{"notes/old-goal.md": filepath.Join("..", "shared"), "draft.md": "shared"} {
		if err := os.Symlink(target, filepath.Join(plan, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	left := sealAndCompareReservation(t, source, sealed)
	joined := strings.Join(left, "\n")
	if len(left) != 2 || !strings.Contains(joined, "notes/old-goal.md") || !strings.Contains(joined, "plan/draft.md") {
		t.Fatalf("left-out list = %q, want both folder links named", left)
	}
}

func TestCopyProofCeremonyInputsRefusesNamesThatDifferOnlyInCase(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "Packets", "a.md"), "a\n")
	writeCeremonyInput(t, filepath.Join(plan, "packets", "b.md"), "b\n")
	entries, err := os.ReadDir(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Skip("this volume folds case, so the two names are one folder")
	}
	_, err = CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err == nil || !strings.Contains(err.Error(), "differ only in case") {
		t.Fatalf("copy error = %v, want a refusal of names that differ only in case", err)
	}
	roots := slices.Clone(ProofCeremonyOwnedIgnoredInputs)
	slices.Sort(roots)
	if _, _, err := remoteProofManifest(context.Background(), source, roots, exec.CommandContext); err == nil || !strings.Contains(err.Error(), "differ only in case") {
		t.Fatalf("reservation error = %v, want the same refusal", err)
	}
}

func TestCopyProofCeremonyInputsRefusesAPacketFolderSpelledWithDotDot(t *testing.T) {
	for _, configured := range []string{"../repo/docs_private/plan/custom-packets", "docs_private/plan/staging/../custom-packets", "docs_private/plan/linked/../custom-packets"} {
		t.Run(configured, func(t *testing.T) {
			refusesPacketFolderSpelling(t, configured)
		})
	}
}

func refusesPacketFolderSpelling(t *testing.T, configured string) {
	t.Setenv("COMPOUND_PACKET_DIR", configured)
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "custom-packets", "row.md"), "row\n")
	writeCeremonyInput(t, filepath.Join(plan, "elsewhere", "deep", "keep.txt"), "keep\n")
	if err := os.Symlink(filepath.Join("elsewhere", "deep"), filepath.Join(plan, "linked")); err != nil {
		t.Fatal(err)
	}
	_, err := CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err == nil || !strings.Contains(err.Error(), "COMPOUND_PACKET_DIR") {
		t.Fatalf("copy error = %v, want a refusal that names COMPOUND_PACKET_DIR", err)
	}
	roots := slices.Clone(ProofCeremonyOwnedIgnoredInputs)
	slices.Sort(roots)
	if _, _, err := remoteProofManifest(context.Background(), source, roots, exec.CommandContext); err == nil || !strings.Contains(err.Error(), "COMPOUND_PACKET_DIR") {
		t.Fatalf("reserve error = %v, want a refusal that names COMPOUND_PACKET_DIR", err)
	}
}

func TestCopyProofCeremonyInputsAcceptsAPacketFolderSpelledThroughARealFolder(t *testing.T) {
	t.Setenv("COMPOUND_PACKET_DIR", "docs_private/plan/tools/../custom-packets")
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "tools", "publish-public-rules.tsv"), "rules\n")
	writeCeremonyInput(t, filepath.Join(plan, "custom-packets", "row.md"), "row\n")
	sealAndCompareReservation(t, source, sealed)
	if body, err := os.ReadFile(filepath.Join(sealed, "docs_private", "plan", "custom-packets", "row.md")); err != nil || string(body) != "row\n" {
		t.Fatalf("sealed packet = %q, %v; want the configured packet copied", body, err)
	}
}

func TestCopyProofCeremonyInputsKeepsAFolderThePacketSpellingStepsBackThrough(t *testing.T) {
	t.Setenv("COMPOUND_PACKET_DIR", "docs_private/plan/staging/old/../../packets")
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "staging", "old", "notes.txt"), "notes\n")
	writeCeremonyInput(t, filepath.Join(plan, "packets", "row.md"), "row\n")
	sealAndCompareReservation(t, source, sealed)
	spelled := sealed + "/docs_private/plan/staging/old/../../packets/row.md"
	if body, err := os.ReadFile(spelled); err != nil || string(body) != "row\n" {
		t.Fatalf("packet through the configured spelling = %q, %v; want the folders it steps back through kept", body, err)
	}
	if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan", "staging", "old", "notes.txt")); !os.IsNotExist(err) {
		t.Fatalf("unselected file stat = %v, want only the folder kept", err)
	}
}

func TestCopyProofCeremonyInputsCopiesEveryLeakRuleFileInTools(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "tools", "team-rules.tsv"), "verify\tteam\tx\n")
	writeCeremonyInput(t, filepath.Join(plan, "tools", "nested", "other.tsv"), "nested\n")
	sealAndCompareReservation(t, source, sealed)
	if body, err := os.ReadFile(filepath.Join(sealed, "docs_private", "plan", "tools", "team-rules.tsv")); err != nil || string(body) != "verify\tteam\tx\n" {
		t.Fatalf("sealed rule file = %q, %v; want a configured rule file in tools copied", body, err)
	}
	if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan", "tools", "nested")); !os.IsNotExist(err) {
		t.Fatalf("nested tools folder stat = %v, want it left out", err)
	}
}

func TestCopyProofCeremonyInputsLeavesOutALinkThatStepsThroughAFile(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "draft.txt"), "draft\n")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "body.md"), "## goal body\n")
	if err := os.Symlink("draft.txt/../body.md", filepath.Join(plan, "notes", "review-goal.md")); err != nil {
		t.Fatal(err)
	}
	left := sealAndCompareReservation(t, source, sealed)
	if len(left) != 1 || !strings.Contains(left[0], "notes/review-goal.md") {
		t.Fatalf("left-out list = %q, want the link through a file named", left)
	}
	if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan", "notes", "review-goal.md")); !os.IsNotExist(err) {
		t.Fatalf("sealed goal link stat = %v, want it left out as the old copy left it out", err)
	}
}

func TestCopyProofCeremonyInputsLeavesOutAGateFolderLinkTheOldCopyDropped(t *testing.T) {
	for name, target := range map[string]string{"outside": "OUTSIDE", "nothing": "missing", "absolute": "ABSOLUTE"} {
		t.Run(name, func(t *testing.T) {
			source, sealed, outside := t.TempDir(), t.TempDir(), t.TempDir()
			plan := filepath.Join(source, "docs_private", "plan")
			writeCeremonyInput(t, filepath.Join(plan, "HANDOFF.md"), "handoff\n")
			writeCeremonyInput(t, filepath.Join(plan, "shared", "row.md"), "row\n")
			writeCeremonyInput(t, filepath.Join(outside, "row.md"), "outside\n")
			switch target {
			case "OUTSIDE":
				target = outside
			case "ABSOLUTE":
				target = filepath.Join(plan, "shared")
			}
			if err := os.Symlink(target, filepath.Join(plan, "packets")); err != nil {
				t.Fatal(err)
			}
			left := sealAndCompareReservation(t, source, sealed)
			if len(left) != 1 || !strings.Contains(left[0], "docs_private/plan/packets -> ") {
				t.Fatalf("left-out list = %q, want the packets link named", left)
			}
			if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan", "packets")); !os.IsNotExist(err) {
				t.Fatalf("a dropped packets link reached the sealed copy: %v", err)
			}
		})
	}
}

func TestCopyProofCeremonyInputsLeavesOutALinkChainThroughAnAbsoluteLink(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "notes", "draft.txt"), "## goal lanes\n")
	if err := os.Symlink(filepath.Join(plan, "notes", "draft.txt"), filepath.Join(plan, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("alias", filepath.Join(plan, "extra-goal.md")); err != nil {
		t.Fatal(err)
	}
	left := sealAndCompareReservation(t, source, sealed)
	if len(left) != 1 || !strings.Contains(left[0], "extra-goal.md -> alias (absolute target)") {
		t.Fatalf("left-out list = %q, want extra-goal.md left out as the old copy did", left)
	}
	if _, err := os.Lstat(filepath.Join(sealed, "docs_private", "plan", "extra-goal.md")); !os.IsNotExist(err) {
		t.Fatalf("a chain through an absolute link reached the sealed copy: %v", err)
	}
}

func TestCopyProofCeremonyInputsRefusesNamesThatDifferOnlyInUnicodeForm(t *testing.T) {
	source, sealed := t.TempDir(), t.TempDir()
	plan := filepath.Join(source, "docs_private", "plan")
	writeCeremonyInput(t, filepath.Join(plan, "caf\u00e9", "a-goal.md"), "a\n")
	writeCeremonyInput(t, filepath.Join(plan, "cafe\u0301", "b-goal.md"), "b\n")
	entries, err := os.ReadDir(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Skip("this volume folds Unicode forms, so the two names are one folder")
	}
	_, err = CopyProofCeremonyInputs(context.Background(), source, sealed, exec.CommandContext)
	if err == nil || !strings.Contains(err.Error(), "differ only in case or Unicode form") {
		t.Fatalf("copy error = %v, want a refusal of names that differ only in Unicode form", err)
	}
}
