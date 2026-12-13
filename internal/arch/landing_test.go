package arch

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/proofscope"
)

func TestGoTestGateRequiresTestLevelPass(t *testing.T) {
	const summary = `{"Action":"pass","Package":"example"}` + "\n"
	for _, action := range []string{"skip", "run", "pass"} {
		var out bytes.Buffer
		gate := proofscope.GoTestOutput{Out: &out}
		data := fmt.Sprintf("{\"Action\":%q,\"Test\":\"TestOne\",\"Package\":\"example\"}\n", action) + summary
		for _, b := range []byte(data) {
			if _, err := gate.Write([]byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if err := gate.Finish(); (err == nil) != (action == "pass") {
			t.Fatalf("%s: %v", action, err)
		}
	}
}

const fixtureHolder = "agent:session:work_example"

func landingFixture(t *testing.T) (string, string, string) {
	t.Helper()
	repo, git := newDocLeakGitRepo(t)
	git("symbolic-ref", "HEAD", "refs/heads/main")
	git("config", "user.name", "Fixture")
	git("config", "user.email", "fixture@example.invalid")
	git("commit", "--allow-empty", "-qm", "base")
	base := landingRev(t, repo, "main")
	git("checkout", "-qb", "candidate")
	git("commit", "--allow-empty", "-qm", "tip")
	tip := landingRev(t, repo, "candidate")
	git("checkout", "-q", "main")
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
"work show work_example --json")
  printf '{"id":"work_example","state":"verifying","authority":{"owner":"agent:lane"},"git_delivery":{"target_worktree_root":"%s","target_local_ref":"refs/heads/main","expected_base_sha":"%s"},"artifact_ids":["commit:%s"]}\n' "$BOUND" "$BASE" "$TIP" ;;
"land-lease status --work work_example --json")
  printf '{"held":%s,"is_expired":%s,"holder":"%s"}\n' "$HELD" "$EXPIRED" "$HOLDER" ;;
*) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "compound"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("BOUND", repo)
	t.Setenv("BASE", base)
	t.Setenv("TIP", tip)
	t.Setenv("HELD", "true")
	t.Setenv("EXPIRED", "false")
	t.Setenv("HOLDER", fixtureHolder)
	return repo, base, tip
}

func landingRev(t *testing.T, repo, ref string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "rev-parse", ref).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func checkLanding(t *testing.T, repo, base, tip, holder, want string) {
	t.Helper()
	script, err := filepath.Abs(filepath.Join(repoRoot, "scripts", "land.py"))
	if err != nil {
		t.Fatal(err)
	}
	before := landingRev(t, repo, "main")
	cmd := exec.Command("python3", "-I", script, "work_example", "agent:lane", holder, base, tip)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if want == "" {
		if err != nil || landingRev(t, repo, "main") != tip {
			t.Fatalf("landing failed: %v %s", err, out)
		}
	} else if err == nil || !strings.Contains(string(out), want) || landingRev(t, repo, "main") != before {
		t.Fatalf("wanted refusal %q without moving main: %v %s", want, err, out)
	}
}

func TestLandingRequiresBoundMainAndFastForward(t *testing.T) {
	repo, base, tip := landingFixture(t)
	t.Setenv("BOUND", t.TempDir())
	checkLanding(t, repo, base, tip, fixtureHolder, "bound main checkout")
	t.Setenv("BOUND", repo)
	gitIn(t, repo, "checkout", "-qb", "other")
	checkLanding(t, repo, base, tip, fixtureHolder, "main moved")
	gitIn(t, repo, "checkout", "-q", "main")
	checkLanding(t, repo, strings.Repeat("0", 40), tip, fixtureHolder, "stale main")
	gitIn(t, repo, "commit", "--allow-empty", "-qm", "divergent")
	checkLanding(t, repo, landingRev(t, repo, "main"), tip, fixtureHolder, "not a fast-forward")
}

func TestLandingRequiresOwnStructuredLease(t *testing.T) {
	repo, base, tip := landingFixture(t)
	for _, holder := range []string{"work_example", ":session:work_example", "agent::work_example", "agent:session:work_other", "agent:session:work_example:" + base} {
		t.Setenv("HOLDER", holder)
		checkLanding(t, repo, base, tip, holder, "invalid lease holder")
	}
	for key, value := range map[string]string{"HELD": "false", "EXPIRED": "true", "HOLDER": "agent:other:work_example"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv("HOLDER", fixtureHolder)
			t.Setenv(key, value)
			checkLanding(t, repo, base, tip, fixtureHolder, "landing lease")
		})
	}
	t.Setenv("HOLDER", fixtureHolder)
	checkLanding(t, repo, base, tip, fixtureHolder, "")
}
