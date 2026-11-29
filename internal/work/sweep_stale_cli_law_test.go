package work

import (
	"bytes"
	"testing"
	"time"
)

type lawSweepStaleArgs struct {
	args            []string
	thresholdValues []string
	dryRun          bool
	yes             bool
	experimental    bool
}

func lawGenerateSweepStaleArgs(c *lawCase) lawSweepStaleArgs {
	var out lawSweepStaleArgs
	for n := c.rng.IntN(6); n > 0; n-- {
		switch c.rng.IntN(9) {
		case 0:
			out.args = append(out.args, "--dry-run")
			out.dryRun = true
		case 1:
			out.args = append(out.args, "--yes")
			out.yes = true
		case 2:
			out.args = append(out.args, ExperimentalSweepStaleMutationsFlag)
			out.experimental = true
		case 3:
			out.args = append(out.args, "--json")
		case 4, 5, 6:
			value := c.pick("", " ", "0", "0s", "-5m", "1h", "90m", "2h30m", "abc", "1.5h", "10", "--json")
			out.args = append(out.args, "--threshold", value)
			out.thresholdValues = append(out.thresholdValues, value)
		case 7:
			out.args = append(out.args, c.pick("--threshold=1h", "--thresh", "-threshold", "stale", "--DRY-RUN"))
		case 8:
			if c.coin() {
				out.args = append(out.args, "--threshold")
				out.thresholdValues = append(out.thresholdValues, "<missing>")
				return out
			}
		}
	}
	return out
}

func lawUnambiguousSweepStale(in lawSweepStaleArgs) (time.Duration, bool) {
	for _, arg := range in.args {
		switch arg {
		case "--dry-run", "--yes", ExperimentalSweepStaleMutationsFlag, "--json", "--threshold":
		default:
			if !lawContainsString(in.thresholdValues, arg) {
				return 0, false
			}
		}
	}
	if len(in.thresholdValues) > 1 || (in.dryRun && in.yes) || in.yes != in.experimental {
		return 0, false
	}
	if len(in.thresholdValues) == 0 {
		return DefaultSweepStaleThreshold, true
	}
	threshold, err := time.ParseDuration(in.thresholdValues[0])
	if err != nil || threshold <= 0 {
		return 0, false
	}
	return threshold, true
}

func lawContainsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestLaw_SweepStaleArgs_OnlyUnambiguousRequestsAreAcceptedAndRefusalsWriteNothing(t *testing.T) {
	c := lawStart(t)
	home := t.TempDir()
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	before := lawTreeDigest(t, home)
	for i := 0; i < c.iterations(3000); i++ {
		in := lawGenerateSweepStaleArgs(c)
		wantThreshold, wantAccept := lawUnambiguousSweepStale(in)
		parsed, err := parseSweepStaleCLIArgs(in.args)
		if wantAccept != (err == nil) {
			c.fatalf("args %q: unambiguous=%v but parse error=%v", in.args, wantAccept, err)
		}
		if err == nil {
			if parsed.threshold != wantThreshold || parsed.dryRun == in.yes {
				c.fatalf("args %q parsed to threshold=%s dryRun=%v, want threshold=%s dryRun=%v", in.args, parsed.threshold, parsed.dryRun, wantThreshold, !in.yes)
			}
			continue
		}
		if SweepStaleCLIRequiresWritableStore(in.args) {
			c.fatalf("refused args %q still classified as needing a writable store", in.args)
		}
		var stdout, stderr bytes.Buffer
		if code := RunWorkSweepStaleCLI(in.args, store, home, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), &stdout, &stderr); code != 2 {
			c.fatalf("refused args %q exited %d, want usage exit 2", in.args, code)
		}
		if diff := lawTreeDiff(before, lawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("refused args %q changed stored bytes: %v", in.args, diff)
		}
	}
}
