package capgraph

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var edgeLineDecodeSeeds = []string{
	`{"kind":"declared_used_by","from":"context:jsonl","to":"skill:account-identity","confidence":1,"weight":1,"provenance":"receipt_declared","source_receipt":"rec_7fde3c30c3e4","created_at":"2026-12-14T17:38:03Z"}`,
	`{"kind":"validated_by","from":"skill:a","to":"rec_1","confidence":0.75,"created_at":"2026-01-01T00:00:00Z"}`,
	`{}`,
	`{"kind":""}`,
	`{"kind":"a","kind":"b"}`,
	`{"Kind":"a","from":"x"}`,
	`{"KIND":"a"}`,
	`{"kind":"a","extra":1}`,
	`{"from":"x","kind":"a"}`,
	`{"kind":"a\"b"}`,
	`{"kind":"a\\b"}`,
	`{"kind":"\u00e9"}`,
	`{"kind":"é"}`,
	"{\"kind\":\"a\tb\"}",
	`{"kind":null}`,
	`{"confidence":null}`,
	`{"confidence":"1"}`,
	`{"confidence":true}`,
	`{"kind":1}`,
	`{"confidence":01}`,
	`{"confidence":1.}`,
	`{"confidence":.5}`,
	`{"confidence":-}`,
	`{"confidence":-0}`,
	`{"confidence":-0.0}`,
	`{"confidence":1e3}`,
	`{"confidence":1E-2}`,
	`{"confidence":1e+2}`,
	`{"confidence":1e}`,
	`{"confidence":1e400}`,
	`{"confidence":1e-400}`,
	`{"confidence":123456789012345678901234567890}`,
	`{"confidence":0.1000000000000000055511151231257827}`,
	`{"kind":"a",}`,
	`{"kind":"a",,"from":"b"}`,
	`{,"kind":"a"}`,
	`{"kind" :"a"}`,
	`{"kind": "a"}`,
	`{ "kind":"a"}`,
	`{"kind":"a"} `,
	`{"kind":"a"}}`,
	`{"kind":"a"`,
	`"kind":"a"}`,
	`{"kind":"a"}x`,
	`{"kind":"a""from":"b"}`,
	`{"kind"}`,
	`{"kind":}`,
	`{"kind:"a"}`,
	`[]`,
	`null`,
	``,
	`{`,
	`}`,
	`{"weight":2,"confidence":1}`,
	`{"source_receipt":"rec_1","provenance":"p"}`,
}

func assertEdgeLineMatchesJSON(t *testing.T, line string) {
	t.Helper()
	got, ok := decodeCanonicalEdgeLine(line)
	if !ok {
		return
	}
	var want Edge
	if err := json.Unmarshal([]byte(line), &want); err != nil {
		t.Fatalf("fast decoder accepted %q but encoding/json rejects it: %v", line, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decode %q:\nfast %#v\njson %#v", line, got, want)
	}
}

func randomEdgeLine(r *rand.Rand) string {
	keys := []string{"kind", "from", "to", "confidence", "weight", "provenance", "source_receipt", "created_at", "Kind", "extra", "evidence_refs"}
	strs := []string{`""`, `"a"`, `"context:jsonl"`, `"rec_7fde3c30c3e4"`, `"a\"b"`, `"a\\b"`, `"\u00e9"`, `"é"`, "\"a\tb\"", `"2026-12-14T17:38:03Z"`, `null`, `1`, `"~ !#$%&'()*+,-./"`}
	nums := []string{`0`, `-0`, `1`, `0.5`, `-2.25`, `1e3`, `1E-2`, `1e+2`, `01`, `1.`, `.5`, `-`, `1e400`, `1e-400`, `3.14159265358979323846`, `null`, `"1"`, `true`, `[]`}
	seps := []string{",", ",", ",", ",", ", ", ",,"}
	var b strings.Builder
	b.WriteString("{")
	n := r.Intn(len(keys) + 1)
	order := r.Perm(len(keys))
	if r.Intn(3) > 0 {
		order = order[:0]
		for i := range keys[:8] {
			if r.Intn(4) > 0 {
				order = append(order, i)
			}
		}
		n = len(order)
		if r.Intn(10) == 0 && n > 0 {
			order = append(order, order[r.Intn(n)])
			n++
		}
	}
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(seps[r.Intn(len(seps))])
		}
		key := keys[order[i]]
		fmt.Fprintf(&b, "%q:", key)
		switch key {
		case "confidence", "weight":
			b.WriteString(nums[r.Intn(len(nums))])
		case "evidence_refs":
			b.WriteString(`["a"]`)
		default:
			b.WriteString(strs[r.Intn(len(strs))])
		}
	}
	b.WriteString("}")
	if r.Intn(20) == 0 {
		b.WriteString(" ")
	}
	return b.String()
}

func TestDecodeCanonicalEdgeLineMatchesEncodingJSON(t *testing.T) {
	for _, line := range edgeLineDecodeSeeds {
		assertEdgeLineMatchesJSON(t, line)
	}
	r := rand.New(rand.NewSource(1))
	fast := 0
	for i := 0; i < 20000; i++ {
		line := randomEdgeLine(r)
		if _, ok := decodeCanonicalEdgeLine(line); ok {
			fast++
		}
		assertEdgeLineMatchesJSON(t, line)
	}
	if fast == 0 {
		t.Fatal("no generated line took the fast path")
	}
	if _, ok := decodeCanonicalEdgeLine(edgeLineDecodeSeeds[0]); !ok {
		t.Fatal("canonical line did not take the fast path")
	}
}

func FuzzDecodeCanonicalEdgeLine(f *testing.F) {
	for _, line := range edgeLineDecodeSeeds {
		f.Add(line)
	}
	f.Fuzz(assertEdgeLineMatchesJSON)
}

func referenceLoadEdges(path string) ([]Edge, error) {
	byKey := map[string]Edge{}
	var order []string
	err := readJSONL(path, func(line []byte) error {
		var e Edge
		if err := json.Unmarshal(line, &e); err != nil {
			return nil
		}
		e = receiptFeedbackStrength(e)
		k := edgeKey(e)
		if _, seen := byKey[k]; !seen {
			order = append(order, k)
		}
		byKey[k] = e
		return nil
	})
	out := make([]Edge, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k])
	}
	return out, err
}

func TestLoadEdgesMatchesReferenceDecode(t *testing.T) {
	home := t.TempDir()
	s := &Store{home: home}
	if err := os.MkdirAll(filepath.Dir(s.edgesLog()), 0o755); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(2))
	var b strings.Builder
	b.WriteString("\n  \n")
	for i := 0; i < 3000; i++ {
		switch r.Intn(12) {
		case 0:
			b.WriteString("   ")
		case 1:
			b.WriteString(`{"kind":"declared_used_by","from":"context:jsonl","to":"skill:x","confidence":1,"source_receipt":"rec_` + fmt.Sprint(r.Intn(5)) + `"`)
		case 2:
			fmt.Fprintf(&b, `{"kind":"validated_by","from":"context:c%d","to":"rec_%d","confidence":%d,"created_at":"t%d"}`, r.Intn(4), r.Intn(4), r.Intn(3), i)
		case 3:
			fmt.Fprintf(&b, `{"kind":"used_by","from":"skill:s%d","to":"skill:t%d","confidence":0.5,"source_receipt":" rec_%d ","created_at":"t%d"}`, r.Intn(3), r.Intn(3), r.Intn(3), i)
		default:
			b.WriteString(randomEdgeLine(r))
		}
		b.WriteString("\n")
	}
	b.WriteString(`{"kind":"tail","from":"a"`)
	if err := os.WriteFile(s.edgesLog(), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got, gotErr := s.loadEdges()
	want, wantErr := referenceLoadEdges(s.edgesLog())
	if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
		t.Fatalf("error: got %v want %v", gotErr, wantErr)
	}
	if len(want) < 10 {
		t.Fatalf("reference decoded only %d edges", len(want))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadEdges differs from the reference decode: got %d edges, want %d", len(got), len(want))
	}
	empty := &Store{home: t.TempDir()}
	got, gotErr = empty.loadEdges()
	want, wantErr = referenceLoadEdges(empty.edgesLog())
	if gotErr != nil || wantErr != nil || !reflect.DeepEqual(got, want) || got == nil {
		t.Fatalf("missing log: got %#v %v want %#v %v", got, gotErr, want, wantErr)
	}
}

func BenchmarkLoadEdges(b *testing.B) {
	home := b.TempDir()
	s := &Store{home: home}
	if err := os.MkdirAll(filepath.Dir(s.edgesLog()), 0o755); err != nil {
		b.Fatal(err)
	}
	var log strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&log, `{"kind":"declared_used_by","from":"context:c%d","to":"skill:s%d","confidence":1,"weight":1,"provenance":"receipt_declared","source_receipt":"rec_%012x","created_at":"2026-12-14T17:38:03Z"}`+"\n", i%50, i%300, i)
	}
	if err := os.WriteFile(s.edgesLog(), []byte(log.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.loadEdges(); err != nil {
			b.Fatal(err)
		}
	}
}
