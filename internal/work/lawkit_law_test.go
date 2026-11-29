package work

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

type lawCase struct {
	t    *testing.T
	seed uint64
	rng  *rand.Rand
}

func lawStart(t *testing.T) *lawCase {
	t.Helper()
	seed := lawDefaultSeed(t.Name())
	if text := os.Getenv("COMPOUND_LAW_SEED"); text != "" {
		parsed, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q is not an unsigned integer: %v", text, err)
		}
		seed = parsed
	}
	return &lawCase{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func lawDefaultSeed(name string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return h.Sum64()
}

func (c *lawCase) iterations(defaultN int) int {
	if text := os.Getenv("COMPOUND_LAW_N"); text != "" {
		if n, err := strconv.Atoi(text); err == nil && n > 0 {
			return n
		}
	}
	return defaultN
}

func (c *lawCase) fatalf(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("[law seed=%d; rerun with COMPOUND_LAW_SEED=%d] "+format, append([]any{c.seed, c.seed}, args...)...)
}

func (c *lawCase) hex(n int) string {
	const digits = "0123456789abcdef"
	out := make([]byte, n)
	for i := range out {
		out[i] = digits[c.rng.IntN(len(digits))]
	}
	return string(out)
}

func (c *lawCase) token(minLen, maxLen int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789_-"
	n := minLen + c.rng.IntN(maxLen-minLen+1)
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[c.rng.IntN(len(alphabet))]
	}
	return string(out)
}

func (c *lawCase) pick(options ...string) string {
	return options[c.rng.IntN(len(options))]
}

func (c *lawCase) coin() bool {
	return c.rng.IntN(2) == 0
}

func lawTreeDigest(t *testing.T, root string) map[string]string {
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

func lawTreeDiff(before, after map[string]string) []string {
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

func (c *lawCase) fill(v reflect.Value, depth int) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(c.token(0, 8))
	case reflect.Bool:
		v.SetBool(c.coin())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(c.rng.Int64N(100))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(c.rng.Uint64N(100))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(c.rng.IntN(1000)) / 8)
	case reflect.Slice:
		switch {
		case depth > 4 || c.rng.IntN(3) == 0:
			v.SetZero()
		case c.rng.IntN(2) == 0:
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		default:
			n := 1 + c.rng.IntN(3)
			slice := reflect.MakeSlice(v.Type(), n, n)
			for i := 0; i < n; i++ {
				c.fill(slice.Index(i), depth+1)
			}
			v.Set(slice)
		}
	case reflect.Map:
		if depth > 4 || v.Type().Key().Kind() != reflect.String || c.coin() {
			v.SetZero()
			return
		}
		m := reflect.MakeMap(v.Type())
		for i := c.rng.IntN(3); i > 0; i-- {
			value := reflect.New(v.Type().Elem()).Elem()
			c.fill(value, depth+1)
			m.SetMapIndex(reflect.ValueOf(c.token(1, 6)).Convert(v.Type().Key()), value)
		}
		v.Set(m)
	case reflect.Pointer:
		if depth > 4 || c.coin() {
			v.SetZero()
			return
		}
		ptr := reflect.New(v.Type().Elem())
		c.fill(ptr.Elem(), depth+1)
		v.Set(ptr)
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(time.Time{}) {
			v.Set(reflect.ValueOf(time.Unix(c.rng.Int64N(4_000_000_000), c.rng.Int64N(1_000_000_000)).UTC()))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			if field.IsExported() && field.Tag.Get("json") != "-" {
				c.fill(v.Field(i), depth+1)
			}
		}
	}
}

func lawLeaves(v reflect.Value, path string, out *[]lawLeaf) {
	switch v.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int64, reflect.Float64, reflect.Slice:
		*out = append(*out, lawLeaf{path: path, value: v})
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				lawLeaves(v.Index(i), path+"["+strconv.Itoa(i)+"]", out)
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			lawLeaves(v.Elem(), path, out)
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(time.Time{}) {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			if field.IsExported() && field.Tag.Get("json") != "-" {
				lawLeaves(v.Field(i), path+"."+field.Name, out)
			}
		}
	}
}

type lawLeaf struct {
	path  string
	value reflect.Value
}

func (c *lawCase) mutateLeaf(leaf lawLeaf) {
	v := leaf.value
	switch v.Kind() {
	case reflect.String:
		current := v.String()
		next := current
		for next == current {
			next = c.token(1, 9)
		}
		v.SetString(next)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Int, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Float64:
		v.SetFloat(v.Float() + 1)
	case reflect.Slice:
		extra := reflect.New(v.Type().Elem()).Elem()
		c.fill(extra, 3)
		if extra.Kind() == reflect.String && extra.String() == "" {
			extra.SetString("x")
		}
		v.Set(reflect.Append(v, extra))
	}
}

func lawTreeBytes(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if d.IsDir() {
			out[rel+"/"] = nil
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		out[rel] = data
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot tree %s: %v", root, err)
	}
	return out
}

func lawNonAppendChanges(before, after map[string][]byte, appendOnlyPrefix string) []string {
	var diff []string
	for path, data := range before {
		other, ok := after[path]
		switch {
		case !ok:
			diff = append(diff, "removed "+path)
		case strings.HasPrefix(path, appendOnlyPrefix) && bytes.HasPrefix(other, data):
		case !bytes.Equal(other, data):
			diff = append(diff, "changed "+path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok && !strings.HasPrefix(path, appendOnlyPrefix) {
			diff = append(diff, "added "+path)
		}
	}
	sort.Strings(diff)
	return diff
}
