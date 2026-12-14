package hook

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"compound/internal/home"
)

func stubDerivedCacheStart(t *testing.T, err error) *[]string {
	t.Helper()
	old := startDerivedCacheRefresh
	t.Cleanup(func() { startDerivedCacheRefresh = old })
	var started []string
	startDerivedCacheRefresh = func(homePath string) error {
		started = append(started, homePath)
		return err
	}
	return &started
}

func staleDerivedCacheHome(t *testing.T, now time.Time) (string, string) {
	t.Helper()
	homePath := t.TempDir()
	old := now.Add(-400 * time.Hour).Format(time.RFC3339)
	writeAllCacheBodies(t, homePath, old)
	return homePath, old
}

func TestOrdinaryHookStartsStaleRebuildOffTheHookPath(t *testing.T) {
	now := time.Now().UTC()
	homePath, old := staleDerivedCacheHome(t, now)
	started := stubDerivedCacheStart(t, nil)

	refreshPostToolCaches(homePath, true, false, now)

	if len(*started) != 1 || (*started)[0] != homePath {
		t.Fatalf("started = %v, want one detached rebuild for %s", *started, homePath)
	}
	if !derivedCacheAttemptClaimed(t, homePath) {
		t.Fatal("the hook must claim the attempt before it starts the detached rebuild")
	}
	for rel, field := range map[string]string{usageRel: "generated_at", tempRel: "computed_at", negRel: "computed_at"} {
		if got := cacheStamp(t, homePath, rel, field); got != old {
			t.Fatalf("%s was rebuilt inside the hook (stamp %q)", rel, got)
		}
	}

	refreshPostToolCaches(homePath, true, false, now.Add(time.Minute))
	if len(*started) != 1 {
		t.Fatalf("a second hook inside the retry window started another rebuild: %v", *started)
	}
}

func TestOrdinaryHookRebuildsInlineWhenTheDetachedStartFails(t *testing.T) {
	now := time.Now().UTC()
	homePath, old := staleDerivedCacheHome(t, now)
	started := stubDerivedCacheStart(t, errors.New("no binary"))

	refreshPostToolCaches(homePath, true, false, now)

	if len(*started) != 1 {
		t.Fatalf("started = %v, want one attempt", *started)
	}
	if got := cacheStamp(t, homePath, usageRel, "generated_at"); got == old {
		t.Fatal("a failed detached start must fall back to the inline rebuild")
	}
	if got := cacheStamp(t, homePath, tempRel, "computed_at"); got == old {
		t.Fatal("memory-temperature was not rebuilt by the inline fallback")
	}
}

func TestFirstDerivedCacheBuildStaysInline(t *testing.T) {
	homePath := t.TempDir()
	started := stubDerivedCacheStart(t, nil)

	refreshPostToolCaches(homePath, true, false, time.Now().UTC())

	if len(*started) != 0 {
		t.Fatalf("a home without a capability-usage body must build inline, started %v", *started)
	}
	for _, rel := range []string{usageRel, tempRel, negRel} {
		if _, err := os.Stat(filepath.Join(homePath, rel)); err != nil {
			t.Fatalf("first inline build did not write %s: %v", rel, err)
		}
	}
}

func TestSkillUseStillRebuildsUsageBeforeTheHookReturns(t *testing.T) {
	now := time.Now().UTC()
	homePath, old := staleDerivedCacheHome(t, now)
	started := stubDerivedCacheStart(t, nil)

	refreshPostToolCaches(homePath, true, true, now)

	if len(*started) != 0 {
		t.Fatalf("a Skill use must keep the inline rebuild, started %v", *started)
	}
	if got := cacheStamp(t, homePath, usageRel, "generated_at"); got == old {
		t.Fatal("a Skill use must reach capability-usage before the hook returns")
	}
}

func TestReplayHookStartsNoDerivedCacheRebuild(t *testing.T) {
	now := time.Now().UTC()
	homePath, _ := staleDerivedCacheHome(t, now)
	started := stubDerivedCacheStart(t, nil)

	refreshPostToolCaches(homePath, false, false, now)

	if len(*started) != 0 || derivedCacheAttemptClaimed(t, homePath) {
		t.Fatalf("a fixture replay must not start or claim a rebuild, started %v", *started)
	}
}

func TestLivePostToolUseReturnsWithoutRebuildingAStaleChain(t *testing.T) {
	now := time.Now().UTC()
	homePath, old := staleDerivedCacheHome(t, now)
	started := stubDerivedCacheStart(t, nil)
	deps := baseDeps()
	deps.HomePath = homePath
	fx := Fixture{
		Hook: "post-tool-use", Harness: "claude_code", Cwd: "/repo/x", Tool: "Bash",
		WorkID: "work_1177cb550af3", Live: true,
	}

	if _, err := Run(fx, deps, fixedNow); err != nil {
		t.Fatal(err)
	}

	if len(*started) != 1 {
		t.Fatalf("started = %v, want one detached rebuild", *started)
	}
	if got := cacheStamp(t, homePath, usageRel, "generated_at"); got != old {
		t.Fatalf("capability-usage was rebuilt inside the hook (stamp %q)", got)
	}
}

func TestDerivedCacheRefreshCommandRebuildsTheChain(t *testing.T) {
	now := time.Now().UTC()
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", now); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-400 * time.Hour).Format(time.RFC3339)
	writeAllCacheBodies(t, homePath, old)
	if _, recorded := claimDerivedCacheAttempt(homePath, now); !recorded {
		t.Fatal("the parent hook's claim could not be written")
	}
	t.Setenv("COMPOUND_HOME", homePath)

	var stderr bytes.Buffer
	if code := RunDerivedCacheRefreshCommand([]string{"extra"}, &stderr); code != 2 {
		t.Fatalf("unexpected argument exit = %d, want 2", code)
	}
	if code := RunDerivedCacheRefreshCommand(nil, &stderr); code != 0 {
		t.Fatalf("exit = %d: %s", code, stderr.String())
	}
	for rel, field := range map[string]string{usageRel: "generated_at", tempRel: "computed_at", negRel: "computed_at"} {
		if got := cacheStamp(t, homePath, rel, field); got == old {
			t.Fatalf("%s was not rebuilt by the detached command", rel)
		}
	}
}

func TestDerivedCacheRefreshCommandRefusesAHomeWithoutAManifest(t *testing.T) {
	now := time.Now().UTC()
	homePath, old := staleDerivedCacheHome(t, now)
	t.Setenv("COMPOUND_HOME", homePath)

	var stderr bytes.Buffer
	if code := RunDerivedCacheRefreshCommand(nil, &stderr); code != 1 {
		t.Fatalf("exit = %d, want 1: %s", code, stderr.String())
	}
	if got := cacheStamp(t, homePath, usageRel, "generated_at"); got != old {
		t.Fatal("a home that fails the mutation check must not be rebuilt")
	}
}

func TestDerivedCacheRefreshCmdRunsTheHookVerbInTheHome(t *testing.T) {
	homePath := t.TempDir()
	t.Setenv("COMPOUND_HOME", "/somewhere/else")
	cmd := derivedCacheRefreshCmd("/opt/bin/compound", homePath)

	if want := []string{"/opt/bin/compound", "hook", "refresh-derived-caches"}; !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("args = %q, want %q", cmd.Args, want)
	}
	if cmd.Path != "/opt/bin/compound" || cmd.Dir != homePath {
		t.Fatalf("path = %q dir = %q", cmd.Path, cmd.Dir)
	}
	if got := cmd.Env[len(cmd.Env)-1]; got != "COMPOUND_HOME="+homePath {
		t.Fatalf("last env entry = %q, want this home to win over the inherited one", got)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Fatal("the child must start in its own session so it outlives the hook")
	}
	if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
		t.Fatal("the child must not hold the hook's stdin, stdout or stderr")
	}
}

func TestOrdinaryHookBuildsInlineWhenTheClaimCannotBeRecorded(t *testing.T) {
	now := time.Now().UTC()
	homePath, old := staleDerivedCacheHome(t, now)
	if err := os.MkdirAll(derivedCacheAttemptPath(homePath), 0o755); err != nil {
		t.Fatal(err)
	}
	started := stubDerivedCacheStart(t, nil)

	refreshPostToolCaches(homePath, true, false, now)

	if len(*started) != 0 {
		t.Fatalf("an unrecorded claim must not start a detached rebuild, started %v", *started)
	}
	if got := cacheStamp(t, homePath, usageRel, "generated_at"); got == old {
		t.Fatal("an unrecorded claim must still rebuild in line, as before")
	}
}
