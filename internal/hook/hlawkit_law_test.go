package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
)

type hlawCase struct {
	t    *testing.T
	seed uint64
	rng  *rand.Rand
}

func hlawStart(t *testing.T) *hlawCase {
	t.Helper()
	seed := hlawDefaultSeed(t.Name())
	if text := os.Getenv("COMPOUND_LAW_SEED"); text != "" {
		parsed, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q is not an unsigned integer: %v", text, err)
		}
		seed = parsed
	}
	return &hlawCase{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func hlawDefaultSeed(name string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return h.Sum64()
}

func (c *hlawCase) iterations(defaultN int) int {
	if text := os.Getenv("COMPOUND_LAW_N"); text != "" {
		if n, err := strconv.Atoi(text); err == nil && n > 0 {
			return n
		}
	}
	return defaultN
}

func (c *hlawCase) fatalf(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("[law seed=%d; rerun with COMPOUND_LAW_SEED=%d] "+format, append([]any{c.seed, c.seed}, args...)...)
}

func (c *hlawCase) hex(n int) string {
	const digits = "0123456789abcdef"
	out := make([]byte, n)
	for i := range out {
		out[i] = digits[c.rng.IntN(len(digits))]
	}
	return string(out)
}

func (c *hlawCase) token(minLen, maxLen int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789_-"
	n := minLen + c.rng.IntN(maxLen-minLen+1)
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[c.rng.IntN(len(alphabet))]
	}
	return string(out)
}

func (c *hlawCase) pick(options ...string) string {
	return options[c.rng.IntN(len(options))]
}

func (c *hlawCase) coin() bool {
	return c.rng.IntN(2) == 0
}

func hlawTreeDigest(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if d.IsDir() {
			out[rel+"/"] = "dir"
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		sum := sha256.Sum256(data)
		out[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("digest tree %s: %v", root, err)
	}
	return out
}

func hlawTreeDiff(before, after map[string]string) []string {
	var diff []string
	for path, sum := range before {
		if other, ok := after[path]; !ok {
			diff = append(diff, "removed "+path)
		} else if other != sum {
			diff = append(diff, "changed "+path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			diff = append(diff, "added "+path)
		}
	}
	sort.Strings(diff)
	return diff
}
