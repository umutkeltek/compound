package flagaudit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"compound/internal/home"
)

const DefaultProbeFlag = "--flag-ratchet-unknown-probe"

const (
	ChildTestPattern = "^TestFlagValidationRatchetChild$"
	ChildEnvActivate = "COMPOUND_TEST_FLAG_AUDIT_CHILD"
	ChildEnvArgs     = "COMPOUND_TEST_FLAG_AUDIT_ARGS"
)

type Probe struct {
	Name string
	Args []string
}

type Options struct {
	ProbeFlag string
	Timeout   time.Duration
	Parallel  int
	Now       time.Time
}

func (o Options) probeFlag() string {
	if o.ProbeFlag != "" {
		return o.ProbeFlag
	}
	return DefaultProbeFlag
}

func (o Options) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return 15 * time.Second
}

func (o Options) parallel() int {
	if o.Parallel > 0 {
		return o.Parallel
	}
	return 8
}

func (o Options) now() time.Time {
	if !o.Now.IsZero() {
		return o.Now
	}
	return time.Now().UTC()
}

type verdict struct {
	silentlyAccepts bool
	exitCode        int
	timedOut        bool
	namedFlag       bool
	probeErr        error
	output          string
}

func RunCensus(t *testing.T, probes []Probe, opts Options) []string {
	t.Helper()

	root := t.TempDir()
	for _, dir := range []string{"path-empty", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatalf("flag audit: mkdir %s: %v", dir, err)
		}
	}

	verdicts := make([]verdict, len(probes))
	var wg sync.WaitGroup
	sem := make(chan struct{}, opts.parallel())
	for i := range probes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			verdicts[i] = runProbe(root, probes[i], i, opts)
		}(i)
	}
	wg.Wait()

	census := make([]string, 0, len(verdicts))
	for i, v := range verdicts {
		name := probes[i].Name
		switch {
		case v.probeErr != nil:
			t.Errorf("flag audit: probe %q could not run: %v; output: %s", name, v.probeErr, v.output)
		case v.timedOut:
			t.Errorf("flag audit: probe %q never settled within %s — the census is incomplete; resolve the hang before trusting the ceiling", name, opts.timeout())
		case v.silentlyAccepts:
			census = append(census, name)
			t.Logf("flag audit: %q SILENTLY ACCEPTS %s (exit 0)", name, opts.probeFlag())
		default:
			t.Logf("flag audit: %q refuses %s (exit %d, names flag: %t)", name, opts.probeFlag(), v.exitCode, v.namedFlag)
		}
	}
	sort.Strings(census)
	return census
}

func runProbe(root string, probe Probe, index int, opts Options) verdict {
	slug := fmt.Sprintf("%03d-%s", index, probeSlug(probe.Name))
	homePath := filepath.Join(root, "homes", slug)
	if err := home.Init(homePath, "test", opts.now()); err != nil {
		return verdict{probeErr: fmt.Errorf("init probe home: %w", err)}
	}
	osHome := filepath.Join(root, "oshome", slug)
	cwd := filepath.Join(root, "cwd", slug)
	for _, dir := range []string{osHome, cwd} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return verdict{probeErr: fmt.Errorf("mkdir probe dir: %w", err)}
		}
	}

	argv := append(append([]string{}, probe.Args...), opts.probeFlag())
	raw, err := json.Marshal(argv)
	if err != nil {
		return verdict{probeErr: fmt.Errorf("marshal probe argv: %w", err)}
	}

	ctx, cancel := context.WithTimeout(context.Background(), opts.timeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run="+ChildTestPattern)
	cmd.Dir = cwd
	cmd.Env = []string{
		ChildEnvActivate + "=1",
		ChildEnvArgs + "=" + base64.RawStdEncoding.EncodeToString(raw),
		"COMPOUND_HOME=" + homePath,
		"HOME=" + osHome,
		"PATH=" + filepath.Join(root, "path-empty"),
		"TMPDIR=" + filepath.Join(root, "tmp"),
	}
	out, err := cmd.CombinedOutput()
	v := verdict{
		output:    truncate(string(out), 400),
		namedFlag: strings.Contains(string(out), opts.probeFlag()),
	}
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		v.timedOut = true
	case err == nil && !v.namedFlag:
		v.silentlyAccepts = true
	default:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			v.exitCode = exitErr.ExitCode()
		} else {
			v.probeErr = err
		}
	}
	return v
}

func EnforceCeiling(census, pinned []string) error {
	censusSet, pinnedSet := sliceSet(census), sliceSet(pinned)
	var added, removed []string
	for name := range censusSet {
		if _, pinned := pinnedSet[name]; !pinned {
			added = append(added, name)
		}
	}
	for name := range pinnedSet {
		if _, live := censusSet[name]; !live {
			removed = append(removed, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	switch {
	case len(added) > 0:
		return fmt.Errorf("census GREW — new command path(s) silently accepting an unknown flag: [%s]. Every new first-party command must refuse unknown flags (pattern: internal/work.ValidateWorkListFlags wired into the work list case of cmd/compound/work_cli.go). If a path genuinely cannot validate flags yet, add it to PinnedSilentAcceptors in internal/flagaudit/ratchet.go AND file an issue that names why (see docs/adr/0009-flag-validation-ratchet.md) — never let the ceiling grow silently", strings.Join(added, ", "))
	case len(removed) > 0:
		return fmt.Errorf("census SHRANK — [%s] now refuse(s) unknown flags; lower the ceiling by removing them from PinnedSilentAcceptors in internal/flagaudit/ratchet.go so the improvement is pinned and cannot regress", strings.Join(removed, ", "))
	}
	return nil
}

var PinnedSilentAcceptors = []string{
	"--version",
	"-v",
	"version",
	"decisions",
	"doctor",
	"home",
	"home doctor",
	"home verify",
	"home where",
	"mcp-transport",
	"route evidence-authority",
}

func sliceSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

func probeSlug(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}
