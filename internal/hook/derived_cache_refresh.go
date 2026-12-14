package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"compound/internal/capgraph"
	"compound/internal/home"
	"compound/internal/mem"
	"compound/internal/negatives"

	"golang.org/x/sys/unix"
)

// DerivedCacheStaleAfter is how old a derived cache may get before PostToolUse
// rebuilds it. 6h matches negatives.StaleAfter and internal/routeevidence's
// account-projection window, so the system has ONE freshness window rather than a
// per-organ collection of them.
const DerivedCacheStaleAfter = 6 * time.Hour

// derivedCacheAttemptRetry throttles retries after a FAILED rebuild. Without it a
// permanently failing build would run on every single tool call.
const derivedCacheAttemptRetry = 30 * time.Minute

// refreshDerivedCaches rebuilds the capability-usage -> memory-temperature chain when
// it has gone stale, and returns the refs it rewrote.
//
// WHY POSTTOOLUSE AND NOT THE READ PATH. The chain terminates on the live orient
// path: contract.loadMemoryTemperatures reads memory-temperature on every prompt and
// feeds a per-claim rank contribution. The obvious fix — refresh on read, the way
// negatives.ReadFresh does — does not fit here, and the numbers are the reason.
// Measured on a real home: a rebuild costs ~0.40s per stage (~0.80s for the chain),
// while a normal user-prompt-submit injection already runs 0.88-1.46s against a
// 1500ms InjectionBudgetMS. Adding a stage would exceed the budget on the very prompt
// where it fired, trip the breaker, and degrade the context it was trying to improve.
// PostToolUse measures ~0.06s and builds no context, so it has the headroom, and it
// runs AFTER the tool result already exists — nothing is waiting on it.
//
// Observed before this existed: both bodies sat at 2026-07-10 for 373 hours with 31
// entries against ~19,090 claim rows, and the builder reported `consumed 0 / ignored 0`
// for every entry because its own input was equally frozen. Nothing rebuilt either
// stage, so the reinforcement half of memory ranking ran on a two-week-old snapshot —
// not absent, which would at least be neutral, but frozen, which biases toward
// whatever was warm two weeks ago.
//
// DEPENDENCY ORDER IS LOAD-BEARING: capability-usage feeds BuildTemperature
// (readInjectedRefUsage), so rebuilding temperature first would derive it from the
// stale usage body and report success while changing nothing that matters.
//
// NON-FATAL on every path. A refresh failure must never fail the tool event; the cost
// of skipping is a stale cache, which is the status quo it is improving on.
// LIVE ONLY. Fixture replay exists to replay a recorded event deterministically, and
// rebuilding ambient caches during a replay is out of scope for it in both directions:
// it makes the replay's cost depend on the temp home's state, and it makes the replay
// mutate state the fixture never described. Measured at ~110ms per fresh home, which a
// replay pays on every single invocation because a new home is always "never built".
// That is a per-replay tax buying nothing — the maintenance this performs is for a real
// session, not for a reconstruction of one.
func refreshDerivedCaches(homePath string, live bool, now time.Time) []string {
	if claimed, _ := claimStaleDerivedCaches(homePath, live, now); !claimed {
		return nil
	}
	return buildDerivedCaches(homePath, now)
}

func claimStaleDerivedCaches(homePath string, live bool, now time.Time) (claimed, recorded bool) {
	if !live || strings.TrimSpace(homePath) == "" {
		return false, false
	}
	// Fail-open: if the running binary cannot be resolved, fall back to window-only
	// staleness rather than refusing to refresh at all.
	codeBuiltAt, codeErr := home.RunningBinaryBuiltAt()
	if codeErr != nil {
		codeBuiltAt = time.Time{}
	}
	if !derivedCachesNeedRefresh(homePath, codeBuiltAt, now) {
		return false, false
	}
	// Claim the attempt BEFORE building. Concurrent lanes all fire PostToolUse, and
	// while the writes are atomic (so a duplicate rebuild is harmless to readers),
	// letting every lane rebuild simultaneously would burn ~0.8s of CPU per lane for
	// one useful result.
	return claimDerivedCacheAttempt(homePath, now)
}

func buildDerivedCaches(homePath string, now time.Time) []string {
	refs := make([]string, 0, 2)
	// Stage 1: capability-usage. Its output is stage 2's input.
	usage, err := capgraph.BuildCapabilityUsage(homePath, capgraph.UsageBuildOptions{GeneratedAt: now})
	if err == nil {
		if _, werr := capgraph.WriteCapabilityUsage(homePath, usage); werr == nil {
			refs = append(refs, capgraph.CapabilityUsageProjectionRef)
		}
	}
	// Stage 2: temperature, which reads what stage 1 just wrote. Attempted even if
	// stage 1 failed — a temperature rebuild over an older usage body is still fresher
	// than leaving temperature itself two weeks old.
	temp, err := mem.BuildTemperature(homePath, mem.TemperatureBuildOptions{Now: now})
	if err == nil {
		if _, werr := mem.WriteTemperature(homePath, temp); werr == nil {
			refs = append(refs, mem.TemperatureProjectionRef)
		}
	}
	// negatives, independent of the chain above and measured at <10ms.
	//
	// Its READ path already self-refreshes (negatives.ReadFresh rebuilds in memory past
	// StaleAfter), so its persisted staleness never reaches a reader — but doctor's
	// criterion is "built by the running binary", which an in-memory rebuild cannot
	// satisfy. Left out, it would sit in the doctor report permanently after every
	// install, with no consequence and no automatic remedy: a standing row that teaches
	// the reader to skip the section. Refreshing it here costs nothing and lets the
	// section actually reach zero, which is what makes a non-zero reading mean something.
	if built, buildErr := negatives.Build(homePath, negatives.BuildOptions{Now: now}); buildErr == nil {
		if _, werr := negatives.WriteProjection(homePath, built); werr == nil {
			refs = append(refs, negatives.ProjectionRef)
		}
	}
	return refs
}

// refreshPostToolCaches runs only after the HookEvent is durable, so a Skill use
// can reach capability-usage before the same hook invocation returns. Ordinary
// tool calls keep the six-hour maintenance cadence.
func refreshPostToolCaches(homePath string, live, forceUsage bool, now time.Time) {
	if !forceUsage {
		if claimed, recorded := claimStaleDerivedCaches(homePath, live, now); claimed && (!recorded || !derivedCacheRefreshDetached(homePath)) {
			buildDerivedCaches(homePath, now)
		}
		return
	}
	refs := refreshDerivedCaches(homePath, live, now)
	if !live || !forceUsage || strings.TrimSpace(homePath) == "" {
		return
	}
	for _, ref := range refs {
		if ref == capgraph.CapabilityUsageProjectionRef {
			return
		}
	}
	usage, err := capgraph.BuildCapabilityUsage(homePath, capgraph.UsageBuildOptions{GeneratedAt: now})
	if err != nil {
		return
	}
	_, _ = capgraph.WriteCapabilityUsage(homePath, usage)
}

const DerivedCacheRefreshVerb = "refresh-derived-caches"

var startDerivedCacheRefresh = func(homePath string) error {
	if sessionEndAdapterRunningUnderTest() {
		return errors.New("a test binary has no hook command to start")
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := derivedCacheRefreshCmd(binary, homePath)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func derivedCacheRefreshCmd(binary, homePath string) *exec.Cmd {
	cmd := exec.Command(binary, "hook", DerivedCacheRefreshVerb)
	cmd.Dir = homePath
	cmd.Env = append(os.Environ(), "COMPOUND_HOME="+homePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

func derivedCacheRefreshDetached(homePath string) bool {
	if _, err := os.Stat(filepath.Join(homePath, filepath.FromSlash(capgraph.CapabilityUsageRelPath))); err != nil {
		return false
	}
	return startDerivedCacheRefresh(homePath) == nil
}

func RunDerivedCacheRefreshCommand(args []string, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: compound hook "+DerivedCacheRefreshVerb)
		return 2
	}
	homePath, err := home.Resolve("")
	if err == nil {
		err = home.RequireMutationCompatible(homePath)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	buildDerivedCaches(homePath, time.Now().UTC())
	return 0
}

// derivedCachesNeedRefresh reports whether either stage is older than the window, OR
// predates the binary now running.
//
// The second criterion is what makes this agree with `compound doctor`, which asks
// "was this body built by the code I am about to trust?" (home.ProjectionFreshnessReport).
// Window-only staleness cannot answer that: right after installing a fix the bodies are
// minutes old — comfortably inside 6h — while being the pre-fix output the fix was
// supposed to replace. That is find_b27a3de99682 exactly, and it is the case where the
// operator most needs the rebuild to be automatic. Without this, doctor reports a gap
// that the refresh structurally cannot close, and the two guards contradict each other.
//
// Cost is bounded by how often a binary is installed, not by how often a tool runs: one
// ~0.8s tool call per install, then the bodies are newer than the binary and both guards
// go quiet.
//
// An UNREADABLE or undated body counts as needing a refresh, matching
// negatives.projectionStale: a body that cannot prove its own age must never be
// trusted as fresh.
// codeBuiltAt is INJECTED rather than read here, following the same rule as the clock:
// a function that resolves its own os.Executable() cannot be tested against a fixture,
// because the test binary is always newer than any fixture timestamp the test writes.
// A zero codeBuiltAt disables the binary comparison and leaves window-only staleness.
func derivedCachesNeedRefresh(homePath string, codeBuiltAt, now time.Time) bool {
	for _, rel := range []string{
		capgraph.CapabilityUsageRelPath,
		"projections/memory-temperature.json",
		"projections/negatives.json",
	} {
		stamp, ok := derivedCacheComputedAt(homePath, rel, time.Now())
		if !ok || now.UTC().Sub(stamp.UTC()) > DerivedCacheStaleAfter {
			return true
		}
		if !codeBuiltAt.IsZero() && stamp.UTC().Before(codeBuiltAt.UTC()) {
			return true
		}
	}
	return false
}

type usageStamp struct {
	Stamp  string `json:"stamp"`
	Digest string `json:"digest"`
}

func usageFileVersion(file *os.File, observed time.Time) string {
	var st unix.Stat_t
	if unix.Fstat(int(file.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino == 0 {
		return ""
	}
	if observed.Sub(time.Unix(st.Ctim.Sec, st.Ctim.Nsec)) < 2*time.Second {
		return ""
	}
	return fmt.Sprintf("usage-v2:%d:%d:%d:%v:%v:", st.Dev, st.Ino, st.Size, st.Mtim, st.Ctim)
}

func derivedCacheComputedAt(homePath, rel string, observed time.Time) (time.Time, bool) {
	path := filepath.Join(homePath, filepath.FromSlash(rel))
	if rel != capgraph.CapabilityUsageRelPath {
		body, err := os.ReadFile(path)
		if err != nil {
			return time.Time{}, false
		}
		return parseCacheStamp(body)
	}
	file, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer file.Close()
	version := usageFileVersion(file, observed)
	memo := filepath.Join(filepath.Dir(derivedCacheAttemptPath(homePath)), "usage-stamp.json")
	var cached usageStamp
	if raw, err := os.ReadFile(memo); err == nil && version != "" && json.Unmarshal(raw, &cached) == nil &&
		cached.Digest == hashStr(version+cached.Stamp) {
		if stamp, err := time.Parse(time.RFC3339, cached.Stamp); err == nil {
			return stamp, true
		}
	}
	var body bytes.Buffer
	if info, err := file.Stat(); err == nil && info.Size() > 0 && info.Size() < 1<<30 {
		body.Grow(int(info.Size()) + bytes.MinRead)
	}
	if _, err := body.ReadFrom(file); err != nil {
		return time.Time{}, false
	}
	stamp, ok := parseCacheStamp(body.Bytes())
	if ok && version != "" && version == usageFileVersion(file, observed) {
		value := stamp.UTC().Format(time.RFC3339Nano)
		raw, _ := json.Marshal(usageStamp{Stamp: value, Digest: hashStr(version + value)})
		_ = home.WriteFileAtomic(memo, raw, 0o600)
	}
	return stamp, ok
}

func parseCacheStamp(body []byte) (time.Time, bool) {
	var doc struct {
		ComputedAt  string `json:"computed_at"`
		GeneratedAt string `json:"generated_at"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return time.Time{}, false
	}
	for _, raw := range []string{doc.ComputedAt, doc.GeneratedAt} {
		if stamp, err := time.Parse(time.RFC3339, strings.TrimSpace(raw)); err == nil {
			return stamp, true
		}
	}
	return time.Time{}, false
}

func derivedCacheAttemptPath(homePath string) string {
	return filepath.Join(homePath, "state", "runs", "derived-cache-refresh", "last-attempt.json")
}

// claimDerivedCacheAttempt records that this process is about to rebuild, and reports
// whether the claim was won.
//
// Coarse on purpose. It is not a lock: two lanes can still race between the read and
// the write, and that is acceptable because the writes are atomic and a duplicate
// rebuild produces an identical valid body. What it prevents is the pathological case
// — every lane on the machine rebuilding on every tool call — and the retry storm from
// a build that fails every time.
func claimDerivedCacheAttempt(homePath string, now time.Time) (claimed, recorded bool) {
	path := derivedCacheAttemptPath(homePath)
	if body, err := os.ReadFile(path); err == nil {
		var doc struct {
			AttemptedAt string `json:"attempted_at"`
		}
		if json.Unmarshal(body, &doc) == nil {
			if stamp, perr := time.Parse(time.RFC3339, strings.TrimSpace(doc.AttemptedAt)); perr == nil {
				if now.UTC().Sub(stamp.UTC()) < derivedCacheAttemptRetry {
					return false, false
				}
			}
		}
	}
	body, err := json.MarshalIndent(map[string]string{
		"schema_version": "compound.derived_cache_refresh_attempt.v0.1",
		"attempted_at":   now.UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return false, false
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, false
	}
	// Best effort: if the marker cannot be written, still rebuild. A missing marker
	// costs a possible duplicate rebuild; refusing to rebuild costs the staleness this
	// exists to remove.
	return true, os.WriteFile(path, body, 0o644) == nil
}
