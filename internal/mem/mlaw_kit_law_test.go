package mem

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

type mlawCase struct {
	t    *testing.T
	seed uint64
	rng  *rand.Rand
}

func mlawStart(t *testing.T) *mlawCase {
	t.Helper()
	seed := mlawSeedFor(t.Name())
	if text := os.Getenv("COMPOUND_LAW_SEED"); text != "" {
		parsed, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q is not an unsigned integer: %v", text, err)
		}
		seed = parsed
	}
	return &mlawCase{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func mlawSeedFor(name string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return h.Sum64()
}

func (c *mlawCase) iterations(defaultN int) int {
	if text := os.Getenv("COMPOUND_LAW_N"); text != "" {
		if n, err := strconv.Atoi(text); err == nil && n > 0 {
			return n
		}
	}
	return defaultN
}

func (c *mlawCase) fatalf(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("[law seed=%d; rerun with COMPOUND_LAW_SEED=%d] "+format, append([]any{c.seed, c.seed}, args...)...)
}

func (c *mlawCase) hex(n int) string {
	const digits = "01234" + "56789" + "abcdef"
	out := make([]byte, n)
	for i := range out {
		out[i] = digits[c.rng.IntN(len(digits))]
	}
	return string(out)
}

func (c *mlawCase) token(minLen, maxLen int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz" + "01234" + "56789" + "_-"
	n := minLen + c.rng.IntN(maxLen-minLen+1)
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[c.rng.IntN(len(alphabet))]
	}
	return string(out)
}

func (c *mlawCase) pick(options ...string) string {
	return options[c.rng.IntN(len(options))]
}

func (c *mlawCase) pickInt(options ...int) int {
	return options[c.rng.IntN(len(options))]
}

func (c *mlawCase) pickOther(current string, options ...string) string {
	for {
		if next := c.pick(options...); next != current {
			return next
		}
	}
}

func (c *mlawCase) coin() bool {
	return c.rng.IntN(2) == 0
}

func (c *mlawCase) pickFloat() float64 {
	return c.pickFloatOf(0, -1, 0.25, 0.5, 0.9, 1, 2)
}

func (c *mlawCase) pickFloatOf(options ...float64) float64 {
	return options[c.rng.IntN(len(options))]
}

func (c *mlawCase) text() string {
	fixed := []string{"", " ", "  ", "\t", "\n", " \t\n ", "0", "-1", "x", " x ", "a\nb", "ünïcödé", "中文", strings.Repeat("s", 300), "../escape", "null", "true", "{}", "\"quoted\"", "line1\nline2", "sha256:" + c.hex(64)}
	if c.coin() {
		return fixed[c.rng.IntN(len(fixed))]
	}
	return c.token(0, 14)
}

func (c *mlawCase) textTokens(minLen, maxLen int) []string {
	switch {
	case c.rng.IntN(4) == 0:
		return nil
	case c.coin():
		return []string{}
	default:
		n := 1 + c.rng.IntN(3)
		out := make([]string, n)
		for i := range out {
			out[i] = c.token(minLen, maxLen)
		}
		return out
	}
}

func (c *mlawCase) intNear(limit int) int {
	switch c.rng.IntN(6) {
	case 0:
		return 0
	case 1:
		return -1
	default:
		return limit - 1 + c.rng.IntN(3)
	}
}

func mlawFill(c *mlawCase, v reflect.Value, depth int) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(c.text())
	case reflect.Float32, reflect.Float64:
		v.SetFloat(c.pickFloat())
	case reflect.Map:
		switch {
		case depth > 3 || c.rng.IntN(4) == 0:
			v.SetZero()
		case c.coin():
			v.Set(reflect.MakeMap(v.Type()))
		default:
			m := reflect.MakeMap(v.Type())
			for i := 1 + c.rng.IntN(3); i > 0; i-- {
				key := "k" + strconv.Itoa(c.rng.IntN(4))
				m.SetMapIndex(reflect.ValueOf(key).Convert(v.Type().Key()), reflect.ValueOf(c.token(1, 6)).Convert(v.Type().Elem()))
			}
			v.Set(m)
		}
	case reflect.Slice:
		switch {
		case depth > 3 || c.rng.IntN(4) == 0:
			v.SetZero()
		case c.coin():
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		default:
			n := 1 + c.rng.IntN(3)
			slice := reflect.MakeSlice(v.Type(), 0, n)
			for i := 0; i < n; i++ {
				elem := reflect.New(v.Type().Elem()).Elem()
				mlawFill(c, elem, depth+1)
				slice = reflect.Append(slice, elem)
			}
			v.Set(slice)
		}
	case reflect.Pointer:
		if depth > 3 || c.rng.IntN(3) == 0 {
			v.SetZero()
			return
		}
		ptr := reflect.New(v.Type().Elem())
		mlawFill(c, ptr.Elem(), depth+1)
		v.Set(ptr)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				mlawFill(c, v.Field(i), depth+1)
			}
		}
	}
}

func mlawJSON(t testing.TB, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return string(data)
}

func mlawTreeDigest(t *testing.T, root string) map[string]string {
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

func mlawTreeDiff(before, after map[string]string) []string {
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

func mlawReadFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func mlawLawClock() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func mlawExistingIDs(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	all, err := s.AllCandidates()
	if err != nil {
		t.Fatalf("list candidates: %v", err)
	}
	out := map[string]bool{}
	for _, cand := range all {
		out[cand.ID] = true
	}
	return out
}
