package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

type clawCase struct {
	t    *testing.T
	seed uint64
	rng  *rand.Rand
}

func clawStart(t *testing.T) *clawCase {
	t.Helper()
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("XDG_CONFIG_HOME", userHome)
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(t.Name()))
	seed := hash.Sum64()
	if raw := os.Getenv("COMPOUND_LAW_SEED"); raw != "" {
		var err error
		seed, err = strconv.ParseUint(raw, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q: %v", raw, err)
		}
	}
	return &clawCase{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, ^seed))}
}

func (c *clawCase) iterations(defaultN int) int {
	c.t.Helper()
	raw := os.Getenv("COMPOUND_LAW_N")
	if raw == "" {
		return defaultN
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		c.fail("COMPOUND_LAW_N=%q must be a positive integer", raw)
	}
	return n
}

func (c *clawCase) fail(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("COMPOUND_LAW_SEED=%d: "+format, append([]any{c.seed}, args...)...)
}

func (c *clawCase) token() string {
	return strconv.FormatUint(c.rng.Uint64(), 36)
}

func (c *clawCase) blank(i int) string {
	return []string{"", " ", "\t\n"}[i%3]
}

func (c *clawCase) cli(home string, args ...string) (int, string) {
	c.t.Helper()
	out, err := runCLIFlagSeam(c.t, home, args...)
	return c.exit(out, err)
}

func (c *clawCase) cliWithInput(home string, input io.Reader, args ...string) (int, string) {
	c.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		c.fail("marshal CLI args: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIFlagSeamChild$")
	cmd.Env = cliFlagSeamEnv(home,
		cliFlagSeamChildEnv+"=1",
		cliFlagSeamArgsEnv+"="+base64.RawStdEncoding.EncodeToString(raw),
	)
	cmd.Stdin = input
	out, err := cmd.CombinedOutput()
	return c.exit(out, err)
}

func (c *clawCase) exit(out []byte, err error) (int, string) {
	c.t.Helper()
	if err == nil {
		return 0, string(bytes.TrimSuffix(out, []byte("PASS\n")))
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() < 0 || exit.ExitCode() > 125 || bytes.Contains(out, []byte("panic:")) {
		c.fail("CLI did not return a normal exit status: %v\n%s", err, out)
	}
	return exit.ExitCode(), string(out)
}

type clawEntry struct {
	mode fs.FileMode
	sum  [sha256.Size]byte
}

func (c *clawCase) snapshot(root string) map[string]clawEntry {
	c.t.Helper()
	entries := make(map[string]clawEntry)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if path == root && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		item := clawEntry{mode: info.Mode()}
		switch {
		case entry.IsDir():
		case entry.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			item.sum = sha256.Sum256([]byte(target))
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			item.sum = sha256.Sum256(data)
		default:
			return errors.New("unexpected special file at " + relative)
		}
		entries[relative] = item
		return nil
	})
	if err != nil {
		c.fail("snapshot %s: %v", root, err)
	}
	return entries
}

func clawChanges(before, after map[string]clawEntry) []string {
	var changes []string
	for path, entry := range before {
		if next, ok := after[path]; !ok {
			changes = append(changes, "removed "+path)
		} else if next != entry {
			changes = append(changes, "changed "+path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			changes = append(changes, "added "+path)
		}
	}
	slices.Sort(changes)
	return changes
}

func (c *clawCase) unchanged(home string, before map[string]clawEntry, args []string, code int, out string) {
	c.t.Helper()
	if diff := clawChanges(before, c.snapshot(home)); len(diff) != 0 {
		c.fail("%q exit=%d changed home: %v\n%s", args, code, diff, out)
	}
}

func (c *clawCase) refused(home string, before map[string]clawEntry, args []string, code int, out string) {
	c.t.Helper()
	if code == 0 {
		c.fail("%q accepted invalid input; home changes: %v\n%s", args, clawChanges(before, c.snapshot(home)), out)
	}
	c.unchanged(home, before, args, code, out)
}

func (c *clawCase) write(path string, data []byte) {
	c.t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		c.fail("write fixture: %v", err)
	}
}

func (c *clawCase) createWork(home, id string) {
	c.t.Helper()
	args := []string{"work", "create", "--work-id", id, "--owner", "codex", "--predicate", "verify " + c.token()}
	if code, out := c.cli(home, args...); code != 0 {
		c.fail("setup %q exit=%d\n%s", args, code, out)
	}
}

func (c *clawCase) claimWork(home, id string) {
	c.t.Helper()
	args := []string{"work", "claim", id, "--by", "codex"}
	if code, out := c.cli(home, args...); code != 0 {
		c.fail("setup %q exit=%d\n%s", args, code, out)
	}
}
