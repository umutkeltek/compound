package mem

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

var ledgerEdgeDecodeSeeds = []string{
	`{"seq":120279,"kind":"reinforces","from":"clm_a","to":"clm_b","confidence":0.8,"created_at":"2026-12-14T17:38:03Z"}`,
	`{"seq":5,"kind":"needs_review","from":"src:x","to":"clm_a","confidence":0,"confidence_delta":-0.25,"created_at":"2026-12-14T17:38:03Z"}`,
	`{"seq":6,"kind":"supersedes","from":"clm_a","to":"clm_b","confidence":1,"evidence_refs":["rec_1"],"created_at":"t"}`,
	`{"seq":6,"kind":"supersedes","evidence_refs":null}`,
	`{}`,
	`{"seq":1,"seq":2}`,
	`{"Seq":1}`,
	`{"KIND":"a"}`,
	`{"kind":"a","seq":1}`,
	`{"seq":1.0}`,
	`{"seq":1.5}`,
	`{"seq":1e2}`,
	`{"seq":1E2}`,
	`{"seq":-0}`,
	`{"seq":-1}`,
	`{"seq":01}`,
	`{"seq":9223372036854775807}`,
	`{"seq":9223372036854775808}`,
	`{"seq":-9223372036854775808}`,
	`{"seq":-9223372036854775809}`,
	`{"seq":"1"}`,
	`{"seq":null}`,
	`{"seq":true}`,
	`{"kind":"a\"b"}`,
	`{"kind":"a\\b"}`,
	`{"kind":"\u00e9"}`,
	`{"kind":"é"}`,
	"{\"kind\":\"a\tb\"}",
	`{"kind":null}`,
	`{"confidence":null}`,
	`{"confidence":1.}`,
	`{"confidence":.5}`,
	`{"confidence":-}`,
	`{"confidence":-0.0}`,
	`{"confidence":1e+2}`,
	`{"confidence":1e}`,
	`{"confidence":1e400}`,
	`{"confidence_delta":-1e-400}`,
	`{"confidence":123456789012345678901234567890}`,
	`{"kind":"a",}`,
	`{"kind":"a",,"from":"b"}`,
	`{"kind" :"a"}`,
	`{"kind": "a"}`,
	`{ "kind":"a"}`,
	`{"kind":"a"} `,
	`{"kind":"a"}}`,
	`{"kind":"a"`,
	`{"kind":"a"}x`,
	`{"kind":"a""from":"b"}`,
	`{"kind":}`,
	`[]`,
	`null`,
	``,
	`{`,
}

func assertLedgerEdgeLineMatchesJSON(t *testing.T, line string) {
	t.Helper()
	var want Edge
	wantErr := json.Unmarshal([]byte(line), &want)
	if fast, ok := decodeCanonicalLedgerEdgeLine(line); ok {
		if wantErr != nil {
			t.Fatalf("fast decoder accepted %q but encoding/json rejects it: %v", line, wantErr)
		}
		if !reflect.DeepEqual(fast, want) {
			t.Fatalf("decode %q:\nfast %#v\njson %#v", line, fast, want)
		}
	}
	got, gotErr := decodeLedgerEdgeLine(line)
	if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
		t.Fatalf("decode %q error: got %v want %v", line, gotErr, wantErr)
	}
	if wantErr == nil && !reflect.DeepEqual(got, want) {
		t.Fatalf("decode %q:\ngot  %#v\njson %#v", line, got, want)
	}
}

func randomLedgerEdgeLine(r *rand.Rand) string {
	keys := []string{"seq", "kind", "from", "to", "confidence", "confidence_delta", "created_at", "evidence_refs", "Kind", "extra"}
	strs := []string{`""`, `"a"`, `"clm_7fde3c30c3e4"`, `"a\"b"`, `"a\\b"`, `"\u00e9"`, `"é"`, "\"a\tb\"", `"2026-12-14T17:38:03Z"`, `null`, `1`, `"~ !#$%&'()*+,-./"`}
	nums := []string{`0`, `-0`, `1`, `0.5`, `-2.25`, `1e3`, `1E-2`, `1e+2`, `01`, `1.`, `.5`, `-`, `1e400`, `1e-400`, `3.14159265358979323846`, `null`, `"1"`, `true`, `9223372036854775808`, `-9223372036854775808`, `120279`}
	seps := []string{",", ",", ",", ",", ", ", ",,"}
	var b strings.Builder
	b.WriteString("{")
	order := r.Perm(len(keys))[:r.Intn(len(keys)+1)]
	if r.Intn(3) > 0 {
		order = order[:0]
		for i := range keys[:7] {
			if r.Intn(4) > 0 {
				order = append(order, i)
			}
		}
		if r.Intn(10) == 0 && len(order) > 0 {
			order = append(order, order[r.Intn(len(order))])
		}
		if r.Intn(10) == 0 {
			order = append(order, 7)
		}
	}
	for i, k := range order {
		if i > 0 {
			b.WriteString(seps[r.Intn(len(seps))])
		}
		key := keys[k]
		fmt.Fprintf(&b, "%q:", key)
		switch key {
		case "seq", "confidence", "confidence_delta":
			b.WriteString(nums[r.Intn(len(nums))])
		case "evidence_refs":
			b.WriteString(`["rec_1","rec_2"]`)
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

func TestDecodeLedgerEdgeLineMatchesEncodingJSON(t *testing.T) {
	for _, line := range ledgerEdgeDecodeSeeds {
		assertLedgerEdgeLineMatchesJSON(t, line)
	}
	r := rand.New(rand.NewSource(1))
	fast := 0
	for i := 0; i < 20000; i++ {
		line := randomLedgerEdgeLine(r)
		if _, ok := decodeCanonicalLedgerEdgeLine(line); ok {
			fast++
		}
		assertLedgerEdgeLineMatchesJSON(t, line)
	}
	if fast == 0 {
		t.Fatal("no generated line took the fast path")
	}
	if _, ok := decodeCanonicalLedgerEdgeLine(ledgerEdgeDecodeSeeds[0]); !ok {
		t.Fatal("canonical line did not take the fast path")
	}
}

func FuzzDecodeLedgerEdgeLine(f *testing.F) {
	for _, line := range ledgerEdgeDecodeSeeds {
		f.Add(line)
	}
	f.Fuzz(assertLedgerEdgeLineMatchesJSON)
}

func validLedgerEdgeLines(r *rand.Rand, n int) []string {
	var lines []string
	for len(lines) < n {
		line := randomLedgerEdgeLine(r)
		var e Edge
		if json.Unmarshal([]byte(line), &e) == nil {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestDecodeCurrentViewEdgesMatchesGenericRows(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	lines := validLedgerEdgeLines(r, 3000)
	var b strings.Builder
	b.WriteString("\n \r\n")
	for i, line := range lines {
		switch i % 7 {
		case 0:
			b.WriteString("  " + line + " \r")
		case 1:
			b.WriteString("\t\n")
			b.WriteString(line)
		default:
			b.WriteString(line)
		}
		b.WriteString("\n")
	}
	cases := map[string][]byte{
		"empty":       nil,
		"blank":       []byte("\n\n  \n"),
		"no-newline":  []byte(lines[0]),
		"mixed":       []byte(b.String()),
		"bad-middle":  []byte(lines[0] + "\n" + lines[1] + "\n{\"seq\":\"x\"}\n" + lines[2] + "\n"),
		"torn-tail":   []byte(b.String() + `{"seq":1,"kind":"a"`),
		"syntax-only": []byte("{\"seq\":1}\n{nope}\n"),
	}
	for name, raw := range cases {
		got, gotErr := decodeCurrentViewEdges(raw, "edges")
		want, wantErr := decodeCurrentViewRows[Edge](raw, "edges")
		if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
			t.Fatalf("%s: error got %v want %v", name, gotErr, wantErr)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: decoded edges differ: got %d want %d", name, len(got), len(want))
		}
	}
}

func TestReadClaimReviewMarksMatchesGenericDecode(t *testing.T) {
	home := t.TempDir()
	s := &Store{home: home}
	if err := os.MkdirAll(filepath.Dir(s.edgesLog()), 0o755); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(3))
	lines := validLedgerEdgeLines(r, 500)
	for i := range 300 {
		lines = append(lines, fmt.Sprintf(`{"seq":%d,"kind":"needs_review","from":"src:s%d","to":"clm_%d","confidence":%d,"confidence_delta":-0.%d,"created_at":"t"}`, 1000+i, i%7, i%11, i%2, i%9+1))
	}
	r.Shuffle(len(lines), func(i, j int) { lines[i], lines[j] = lines[j], lines[i] })
	for _, tail := range []string{"", "\n", "\n{\"seq\":9,\"kind\":\"needs_rev", "\n{\"seq\":\"x\"}\n"} {
		if err := os.WriteFile(s.edgesLog(), []byte(strings.Join(lines, "\n")+tail), 0o644); err != nil {
			t.Fatal(err)
		}
		var gotVisited []Edge
		got, gotErr := s.readClaimReviewMarks(1<<62, func(e Edge) { gotVisited = append(gotVisited, e) })
		var wantVisited []Edge
		wantErr := readJSONL(s.edgesLog(), func(line []byte) error {
			var e Edge
			if err := json.Unmarshal(line, &e); err != nil {
				return err
			}
			wantVisited = append(wantVisited, e)
			return nil
		})
		if (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("tail %q: error got %v want %v", tail, gotErr, wantErr)
		}
		if gotErr != nil {
			continue
		}
		if !reflect.DeepEqual(gotVisited, wantVisited) {
			t.Fatalf("tail %q: visited edges differ: got %d want %d", tail, len(gotVisited), len(wantVisited))
		}
		if len(got) == 0 {
			t.Fatalf("tail %q: no review marks", tail)
		}
	}
}

func BenchmarkDecodeCurrentViewEdges(b *testing.B) {
	var raw strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&raw, `{"seq":%d,"kind":"reinforces","from":"clm_%012x","to":"clm_%012x","confidence":0.8,"created_at":"2026-12-14T17:38:03Z"}`+"\n", i+1, i, i/3)
	}
	data := []byte(raw.String())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := decodeCurrentViewEdges(data, "edges"); err != nil {
			b.Fatal(err)
		}
	}
}
