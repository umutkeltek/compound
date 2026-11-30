package product

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"
)

type pdlawCase struct {
	t    *testing.T
	seed uint64
	rng  *rand.Rand
}

func pdlawStart(t *testing.T) *pdlawCase {
	t.Helper()
	h := fnv.New64a()
	_, _ = h.Write([]byte(t.Name()))
	seed := h.Sum64()
	if text := os.Getenv("COMPOUND_LAW_SEED"); text != "" {
		parsed, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q is not an unsigned integer: %v", text, err)
		}
		seed = parsed
	}
	return &pdlawCase{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b9))}
}

func (c *pdlawCase) iterations(defaultN int) int {
	if text := os.Getenv("COMPOUND_LAW_N"); text != "" {
		if n, err := strconv.Atoi(text); err == nil && n > 0 {
			return n
		}
	}
	return defaultN
}

func (c *pdlawCase) fatalf(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("[law seed=%d; rerun with COMPOUND_LAW_SEED=%d] "+format, append([]any{c.seed, c.seed}, args...)...)
}

func (c *pdlawCase) intN(n int) int {
	return c.rng.IntN(n)
}

func (c *pdlawCase) coin() bool {
	return c.rng.IntN(2) == 0
}

func (c *pdlawCase) pick(options ...string) string {
	return options[c.rng.IntN(len(options))]
}

func (c *pdlawCase) pickInt(options ...int) int {
	return options[c.rng.IntN(len(options))]
}

func (c *pdlawCase) pickFloat(options ...float64) float64 {
	return options[c.rng.IntN(len(options))]
}

func pdlawPickOf[V any](c *pdlawCase, options ...V) V {
	return options[c.rng.IntN(len(options))]
}

func (c *pdlawCase) token(minLen, maxLen int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz" + "01234" + "56789_"
	n := minLen + c.rng.IntN(maxLen-minLen+1)
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[c.rng.IntN(len(alphabet))]
	}
	return string(out)
}

func (c *pdlawCase) shuffle(n int, swap func(i, j int)) {
	for i := n - 1; i > 0; i-- {
		swap(i, c.rng.IntN(i+1))
	}
}

func (c *pdlawCase) text() string {
	fixed := []string{"", " ", "  ", "\t", "\n", " \t\n ", "0", "-1", "x", " x ", "a\nb", "ünïcödé", "中文", "null", "true", "{}", "\"quoted\"", "line1\nline2", "../escape"}
	if c.coin() {
		return fixed[c.rng.IntN(len(fixed))]
	}
	return c.token(0, 14)
}

func pdlawJSON(t testing.TB, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return string(data)
}

func pdlawTreeDigest(t *testing.T, root string) map[string]string {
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

func pdlawTreeDiff(before, after map[string]string) []string {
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

func pdlawRead(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func pdlawWrite(t testing.TB, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func pdlawSortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func pdlawDay(offset int) string {
	return time.Date(2026, time.October, 20, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -offset).Format("2006-01-02")
}
