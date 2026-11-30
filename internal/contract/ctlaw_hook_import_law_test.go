package contract

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"compound/internal/hookplan"
)

type ctlawRun struct {
	t    *testing.T
	rng  *rand.Rand
	seed uint64
}

func ctlawStart(t *testing.T) ctlawRun {
	t.Helper()
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(t.Name()))
	seed := hash.Sum64()
	if value := os.Getenv("COMPOUND_LAW_SEED"); value != "" {
		var err error
		seed, err = strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatalf("parse COMPOUND_LAW_SEED %q: %v", value, err)
		}
	}
	return ctlawRun{t: t, rng: rand.New(rand.NewPCG(seed, 31)), seed: seed}
}

func (c ctlawRun) fail(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("seed=%d: "+format, append([]any{c.seed}, args...)...)
}

func (c ctlawRun) cases(defaultCount int) int {
	if count, err := strconv.Atoi(os.Getenv("COMPOUND_LAW_N")); err == nil && count > 0 {
		return count
	}
	return defaultCount
}

func (c ctlawRun) dir() string {
	c.t.Helper()
	dir, err := filepath.EvalSymlinks(c.t.TempDir())
	if err != nil {
		c.fail("resolve temporary path: %v", err)
	}
	return dir
}

func (c ctlawRun) write(path, body string) {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		c.fail("create fixture directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		c.fail("write fixture: %v", err)
	}
}

func (c ctlawRun) read(path string) []byte {
	c.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		c.fail("read fixture: %v", err)
	}
	return data
}

func ctlawDigest(body string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
}

func TestLaw_HookImport_ReplacesOnlySelectedManagedHooks(t *testing.T) {
	c := ctlawStart(t)
	home, harnessHome := c.dir(), c.dir()
	t.Setenv("HOME", harnessHome)
	t.Setenv("COMPOUND_HOME", home)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	config := filepath.Join(harnessHome, "hooks.json")
	c.write(filepath.Join(harnessHome, ".local", "bin", "compound"), "managed")
	c.write(filepath.Join(harnessHome, "Peer.hook.ts"), "external")
	c.write(config, `{"hooks":{"SessionStart":[{"hooks":[{"command":"$HOME/.local/bin/compound hook session-start"},{"command":"$HOME/Peer.hook.ts"}]}]}}`)
	initial, err := ImportCodexHooksJSON(home, config, now)
	if err != nil {
		c.fail("establish initial import: %v", err)
	}
	managedRef := filepath.Join(harnessHome, ".local", "bin", "compound")
	peerRef := filepath.Join(harnessHome, "Peer.hook.ts")
	want := make(map[string]InstalledHook)
	for _, row := range initial.Manifest.Hooks {
		want[row.Ref] = row
	}
	if len(want) != 2 || want[managedRef].Status != "current" || want[peerRef].Status != "preserved_external" {
		c.fail("shared slot has managed=%q external=%q, want current and preserved_external", want[managedRef].Status, want[peerRef].Status)
	}

	harnesses := []string{"claude_code", "codex", "opencode"}
	for step := 0; step < c.cases(30); step++ {
		beforeManifest := c.read(InstalledHooksPath(home))
		beforeProvenance := c.read(InstalledHooksSourceAuthorityPath(home))
		count := 1 + c.rng.IntN(len(harnesses))
		bad := step%5 == 4
		check := step%11 == 9
		report := hookplan.HookInstallReport{Check: check}
		pending := make(map[string]InstalledHook)
		selected := make(map[string]bool)
		for i, index := range c.rng.Perm(len(harnesses))[:count] {
			harnessName := harnesses[index]
			selected[harnessName] = true
			event := []string{"PreToolUse", "SessionStart", "PostToolUse"}[c.rng.IntN(3)]
			status := "current"
			if event == "PreToolUse" {
				status = "non_blocking"
			}
			matcher := []string{"", "*", "  shell  "}[c.rng.IntN(3)]
			wantMatcher := map[string]string{"": "", "*": "*", "  shell  ": "shell"}[matcher]
			ref := fmt.Sprintf("handler:fixture-%d-%d", step, i)
			path := filepath.Join(harnessHome, harnessName+".json")
			body := fmt.Sprintf("{\"revision\":%d}", step)
			c.write(path, body)
			revision := ctlawDigest(body)
			if bad && i == count-1 {
				revision = ctlawDigest(body + " ")
			}
			report.Entries = append(report.Entries, hookplan.HookInstallEntry{
				Harness: harnessName, ConfigPath: path, ConfigRevision: revision,
				Bindings: []hookplan.HookInstallBinding{{Event: event, Matcher: matcher, Command: ref}},
			})
			pending[ref] = InstalledHook{
				Harness: harnessName, Name: event, Event: event, Matcher: wantMatcher,
				Ref: ref, InvocationRevision: ctlawDigest(ref)[:19], Status: status,
			}
		}
		_, err := ImportHookInstallReport(home, harnessHome, report, now.Add(time.Duration(step+1)*time.Second))
		if bad || check {
			if err == nil || !bytes.Equal(beforeManifest, c.read(InstalledHooksPath(home))) ||
				!bytes.Equal(beforeProvenance, c.read(InstalledHooksSourceAuthorityPath(home))) {
				c.fail("step %d (wrong revision=%t, check=%t): refusal changed authority or was accepted: %v", step, bad, check, err)
			}
			continue
		}
		if err != nil {
			c.fail("step %d: import accepted fixture: %v", step, err)
		}
		for ref, row := range want {
			if selected[row.Harness] && row.Status != "preserved_external" {
				delete(want, ref)
			}
		}
		for ref, row := range pending {
			want[ref] = row
		}
		got, err := LoadInstalledHooksManifest(home)
		if err != nil || len(got.Hooks) != len(want) {
			c.fail("step %d: got %d rows, want %d: %v (%+v)", step, len(got.Hooks), len(want), err, got.Hooks)
		}
		for _, row := range got.Hooks {
			if expected := want[row.Ref]; !reflect.DeepEqual(row, expected) {
				c.fail("step %d: got row %+v, want %+v", step, row, expected)
			}
		}
	}
}
