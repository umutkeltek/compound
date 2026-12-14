package capgraph

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var nodeVectorDecodeSeeds = []string{
	"{\n  \"vectors\": {\n    \"skill:a\": [\n      0.5,\n      -0.25\n    ]\n  }\n}\n",
	`{"vectors":{"a":[1,2,3],"b":[-0.011502401,1e-3,4E+2]}}`,
	`{"vectors":{"a":[0.001834488648455590,-0.001834488648455590]}}`,
	`{"vectors":{}}`,
	`{"vectors":{"a":[]}}`,
	`{"vectors":null}`,
	`{"vectors":{"a":null}}`,
	`{"vectors":{"a":[null]}}`,
	`{}`,
	`{"Vectors":{"a":[1]}}`,
	`{"VECTORS":{"a":[1]}}`,
	`{"vectors":{"a":[1]},"vectors":{"b":[2]}}`,
	`{"vectors":{"a":[1]},"extra":1}`,
	`{"vectors":{"a":[1],"a":[2]}}`,
	`{"vectors":{"a\"b":[1]}}`,
	`{"vectors":{"a\\b":[1]}}`,
	`{"vectors":{"é":[1]}}`,
	`{"vectors":{"é":[1]}}`,
	"{\"vectors\":{\"a\tb\":[1]}}",
	`{"vectors":{"a":[01]}}`,
	`{"vectors":{"a":[1.]}}`,
	`{"vectors":{"a":[.5]}}`,
	`{"vectors":{"a":[-]}}`,
	`{"vectors":{"a":[-0]}}`,
	`{"vectors":{"a":[-0.0]}}`,
	`{"vectors":{"a":[1e]}}`,
	`{"vectors":{"a":[1e39]}}`,
	`{"vectors":{"a":[-1e39]}}`,
	`{"vectors":{"a":[3.4028235e38]}}`,
	`{"vectors":{"a":[3.4028236e38]}}`,
	`{"vectors":{"a":[1e-46]}}`,
	`{"vectors":{"a":[1e-400]}}`,
	`{"vectors":{"a":[1.401298464324817e-45]}}`,
	`{"vectors":{"a":[0.1000000000000000055511151231257827]}}`,
	`{"vectors":{"a":[1.00000005960464477539062500001]}}`,
	`{"vectors":{"a":[1.000000059604644775390625]}}`,
	`{"vectors":{"a":[123456789012345678901234567890]}}`,
	`{"vectors":{"a":["1"]}}`,
	`{"vectors":{"a":[true]}}`,
	`{"vectors":{"a":[1,]}}`,
	`{"vectors":{"a":[,1]}}`,
	`{"vectors":{"a":[1 2]}}`,
	`{"vectors":{"a":[1],}}`,
	`{"vectors":{,"a":[1]}}`,
	`{"vectors":{"a":[1]}`,
	`{"vectors":{"a":[1]}}}`,
	`{"vectors":{"a":[1]}}x`,
	`{"vectors":{"a":[1]}} `,
	" \t\r\n{ \"vectors\" : { \"a\" : [ 1 , 2 ] } } \n",
	`{"vectors":{"a" [1]}}`,
	`{"vectors":{"a":1}}`,
	`{"vectors":[]}`,
	`[]`,
	`null`,
	``,
	`{`,
	"\xef\xbb\xbf{\"vectors\":{}}",
	"{\"vectors\":{\"a\":[1]}}\x00",
	"{\"vectors\":{\"a\":[1 ]}}",
}

func assertNodeVectorFileMatchesJSON(t *testing.T, raw []byte) {
	t.Helper()
	got, ok := decodeCanonicalNodeVectorFile(raw)
	if !ok {
		return
	}
	var want nodeVectorFile
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("fast decoder accepted %q but encoding/json rejects it: %v", raw, err)
	}
	if err := sameNodeVectors(got.Vectors, want.Vectors); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
}

func sameNodeVectors(got, want map[string][]float32) error {
	if (got == nil) != (want == nil) || len(got) != len(want) {
		return fmt.Errorf("maps differ: fast %d entries (nil %v), json %d entries (nil %v)", len(got), got == nil, len(want), want == nil)
	}
	for id, w := range want {
		g, ok := got[id]
		if !ok {
			return fmt.Errorf("fast decoder lost %q", id)
		}
		if (g == nil) != (w == nil) || len(g) != len(w) {
			return fmt.Errorf("%q: fast %v, json %v", id, g, w)
		}
		for i := range w {
			if math.Float32bits(g[i]) != math.Float32bits(w[i]) {
				return fmt.Errorf("%q[%d]: fast %08x, json %08x", id, i, math.Float32bits(g[i]), math.Float32bits(w[i]))
			}
		}
	}
	return nil
}

func randomFloatText(r *rand.Rand) string {
	switch r.Intn(12) {
	case 0:
		return strconv.FormatFloat(float64(math.Float32frombits(r.Uint32())), 'g', -1, 32)
	case 1:
		return strconv.FormatFloat(r.NormFloat64()*1e-40, 'g', -1, 64)
	case 2:
		return strconv.FormatFloat(r.NormFloat64(), 'g', 1+r.Intn(30), 64)
	case 3:
		return strconv.FormatFloat(r.NormFloat64()*1e38*float64(1+r.Intn(4)), 'e', -1, 64)
	case 4:
		return []string{"0", "-0", "1", "01", "1.", ".5", "-", "1e", "1e400", "-1e-400", "null", `"1"`, "true", "1.5E+3", "2e-7"}[r.Intn(15)]
	case 5, 6:
		narrow := float32(r.NormFloat64() * 0.05)
		mid := (float64(narrow) + float64(math.Nextafter32(narrow, float32(math.Inf(1))))) / 2
		return strconv.FormatFloat(mid, 'g', 16+r.Intn(3), 64)
	default:
		return strconv.FormatFloat(float64(float32(r.NormFloat64()*0.05)), 'g', -1, 32)
	}
}

func randomNodeVectorFile(r *rand.Rand) []byte {
	keys := []string{"skill:a", "adapter:mcporter", "rule:x", "a\\\"b", "é", "skill:a", ""}
	spaces := []string{"", "", "", " ", "\n  ", "\t", "\r\n"}
	sp := func() string { return spaces[r.Intn(len(spaces))] }
	var b strings.Builder
	b.WriteString(sp() + "{" + sp())
	top := `"vectors"`
	if r.Intn(25) == 0 {
		top = []string{`"Vectors"`, `"vector"`, `"vectors" , "x"`}[r.Intn(3)]
	}
	b.WriteString(top + sp() + ":" + sp() + "{")
	n := r.Intn(4)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(sp() + "," + sp())
		}
		key := keys[r.Intn(len(keys))]
		if r.Intn(2) == 0 {
			key = fmt.Sprintf("node:%d", r.Intn(1000))
		}
		b.WriteString(`"` + key + `"` + sp() + ":" + sp() + "[")
		m := r.Intn(6)
		for j := 0; j < m; j++ {
			if j > 0 {
				b.WriteString(sp() + "," + sp())
			}
			b.WriteString(randomFloatText(r))
		}
		b.WriteString(sp() + "]")
	}
	b.WriteString(sp() + "}" + sp() + "}" + sp())
	if r.Intn(30) == 0 {
		b.WriteString("x")
	}
	return []byte(b.String())
}

func TestDecodeCanonicalNodeVectorFileMatchesEncodingJSON(t *testing.T) {
	for _, raw := range nodeVectorDecodeSeeds {
		assertNodeVectorFileMatchesJSON(t, []byte(raw))
	}
	r := rand.New(rand.NewSource(7))
	fast := 0
	for i := 0; i < 20000; i++ {
		raw := randomNodeVectorFile(r)
		if _, ok := decodeCanonicalNodeVectorFile(raw); ok {
			fast++
		}
		assertNodeVectorFileMatchesJSON(t, raw)
	}
	if fast < 1000 {
		t.Fatalf("only %d generated files took the fast path", fast)
	}
	if _, ok := decodeCanonicalNodeVectorFile([]byte(nodeVectorDecodeSeeds[0])); !ok {
		t.Fatal("indented cache file did not take the fast path")
	}
}

func TestDecodeNodeVectorFileFallsBackWithEncodingJSONErrors(t *testing.T) {
	for _, raw := range nodeVectorDecodeSeeds {
		got, gotErr := decodeNodeVectorFile([]byte(raw))
		var want nodeVectorFile
		wantErr := json.Unmarshal([]byte(raw), &want)
		if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && gotErr.Error() != wantErr.Error()) {
			t.Fatalf("decode %q: error %v, encoding/json %v", raw, gotErr, wantErr)
		}
		if err := sameNodeVectors(got.Vectors, want.Vectors); err != nil {
			t.Fatalf("decode %q: %v", raw, err)
		}
	}
}

func syntheticNodeVectors(nodes, dim int) map[string][]float32 {
	r := rand.New(rand.NewSource(3))
	vectors := make(map[string][]float32, nodes)
	for i := 0; i < nodes; i++ {
		vec := make([]float32, dim)
		for j := range vec {
			vec[j] = float32(r.NormFloat64() * 0.05)
		}
		switch i % 50 {
		case 1:
			vec[0] = math.Float32frombits(1)
		case 2:
			vec[0] = math.MaxFloat32
		case 3:
			vec[0] = float32(math.Copysign(0, -1))
		case 4:
			vec[0] = math.SmallestNonzeroFloat32 * 3
		}
		vectors[fmt.Sprintf("skill:node-%04d", i)] = vec
	}
	return vectors
}

func TestWrittenNodeVectorCacheTakesFastPathBitForBit(t *testing.T) {
	dir := t.TempDir()
	vectors := syntheticNodeVectors(60, 768)
	manifest := nodeVectorManifest{SchemaVersion: capgraphSemanticCacheSchemaVersion, EmbedderIdentity: "stub", Dim: 768}
	if err := writeNodeVectorCache(dir, manifest, vectors); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := decodeCanonicalNodeVectorFile(raw)
	if !ok {
		t.Fatal("written cache file did not take the fast path")
	}
	if err := sameNodeVectors(got.Vectors, vectors); err != nil {
		t.Fatal(err)
	}
	var want nodeVectorFile
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if err := sameNodeVectors(got.Vectors, want.Vectors); err != nil {
		t.Fatal(err)
	}
}

func FuzzDecodeCanonicalNodeVectorFile(f *testing.F) {
	for _, raw := range nodeVectorDecodeSeeds {
		f.Add([]byte(raw))
	}
	f.Fuzz(assertNodeVectorFileMatchesJSON)
}

func BenchmarkReadNodeVectors(b *testing.B) {
	dir := b.TempDir()
	manifest := nodeVectorManifest{SchemaVersion: capgraphSemanticCacheSchemaVersion, EmbedderIdentity: "stub", Dim: 768}
	if err := writeNodeVectorCache(dir, manifest, syntheticNodeVectors(1000, 768)); err != nil {
		b.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "vectors.json"))
	if err != nil {
		b.Fatal(err)
	}
	b.Run("fast", func(b *testing.B) {
		b.SetBytes(int64(len(raw)))
		b.ReportAllocs()
		for b.Loop() {
			if _, ok := decodeCanonicalNodeVectorFile(raw); !ok {
				b.Fatal("fallback")
			}
		}
	})
	b.Run("encoding_json", func(b *testing.B) {
		b.SetBytes(int64(len(raw)))
		b.ReportAllocs()
		for b.Loop() {
			var file nodeVectorFile
			if err := json.Unmarshal(raw, &file); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("readNodeVectors", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := readNodeVectors(dir, 768); err != nil {
				b.Fatal(err)
			}
		}
	})
}
