package mem

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var ledgerClaimDecodeSeeds = []string{
	`{"id":"cl_3ea05141_000","seq":1,"entity":"example-os","predicate":"decided","object":"Created GOAL.md as the binding goal file.","valid_from":"2026-06-24T12:27:46.536822Z","confidence":0.9,"derivation":"extracted","claim_type":"decision","qualifiers":{"domain":"goal-file-creation"},"promotion_basis":"explicit_confirmation","evidence_refs":["ev_3ea05141_000"],"supersedes":"cl_old","visibility":"operational","created_at":"2026-06-24T12:27:46.536822Z"}`,
	`{"id":"a","seq":2,"entity":"e","predicate":"p","object":"o","confidence":0.7,"derivation":"d","claim_type":"decision","qualifiers":{"domain":"x","scope":"y"},"promotion_basis":"b","evidence_refs":["ev_a","ev_b"],"visibility":"retired","created_at":"t","valid_from":"t"}`,
	`{"id":"a","seq":3,"entity":"e","predicate":"p","object":"o","valid_from":"v","confidence":1,"derivation":"d","provenance_lane":"lane","claim_type":"fact","canon_class":"c","qualifiers":{},"topic_refs":["t1"],"promotion_basis":"b","evidence_refs":[],"supersedes":"s","visibility":"volatile","expires_at":"x","cooled_reason":"r","state":"needs_review","review_refs":["r1"],"confidence_delta":-0.25,"created_at":"t","adjudication_operation_key":"k"}`,
	`{"evidence_refs":null}`,
	`{"qualifiers":null}`,
	`{"topic_refs":null}`,
	`{"qualifiers":{"a":"1","a":"2"}}`,
	`{"qualifiers":{"a":1}}`,
	`{"qualifiers":{"a":null}}`,
	`{"qualifiers":{"a":"1",}}`,
	`{"qualifiers":{,"a":"1"}}`,
	`{"qualifiers":{"a" :"1"}}`,
	`{"qualifiers":{"a\"b":"1"}}`,
	`{"qualifiers":{"":""}}`,
	`{"qualifiers":{}`,
	`{"qualifiers":{"a":"1"`,
	`{"qualifiers":[]}`,
	`{"evidence_refs":["a",]}`,
	`{"evidence_refs":[,"a"]}`,
	`{"evidence_refs":["a" ,"b"]}`,
	`{"evidence_refs":[ ]}`,
	`{"evidence_refs":[1]}`,
	`{"evidence_refs":[null]}`,
	`{"evidence_refs":["a"}`,
	`{"evidence_refs":[`,
	`{"evidence_refs":{}}`,
	`{"evidence_refs":"a"}`,
	`{"review_refs":["a","a"]}`,
	`{}`,
	`{"id":"a","id":"b"}`,
	`{"ID":"a"}`,
	`{"Seq":1}`,
	`{"seq":1,"Seq":2}`,
	`{"Qualifiers":{"a":"b"}}`,
	`{"unknown":"a"}`,
	`{"seq":1.0}`,
	`{"seq":1e2}`,
	`{"seq":-0}`,
	`{"seq":01}`,
	`{"seq":9223372036854775807}`,
	`{"seq":9223372036854775808}`,
	`{"seq":"1"}`,
	`{"seq":null}`,
	`{"object":"a\"b"}`,
	`{"object":"a\\b"}`,
	`{"object":"\u00e9"}`,
	`{"object":"é"}`,
	"{\"object\":\"a\tb\"}",
	"{\"object\":\"a\x7fb\"}",
	`{"object":null}`,
	`{"object":1}`,
	`{"confidence":null}`,
	`{"confidence":1.}`,
	`{"confidence":.5}`,
	`{"confidence":-0.0}`,
	`{"confidence":1e400}`,
	`{"confidence_delta":-1e-400}`,
	`{"confidence":0.1000000000000000055511151231257827}`,
	`{"id":"a",}`,
	`{"id":"a",,"seq":1}`,
	`{"id" :"a"}`,
	`{"id": "a"}`,
	`{ "id":"a"}`,
	`{"id":"a"} `,
	`{"id":"a"}}`,
	`{"id":"a"`,
	`{"id":"a"}x`,
	`{"id":"a""seq":1}`,
	`{"id":}`,
	`[]`,
	`null`,
	``,
	`{`,
}

func assertLedgerClaimLineMatchesJSON(t *testing.T, line string) {
	t.Helper()
	var want Claim
	wantErr := json.Unmarshal([]byte(line), &want)
	if fast, ok := decodeCanonicalLedgerClaimLine(line); ok {
		if wantErr != nil {
			t.Fatalf("fast decoder accepted %q but encoding/json rejects it: %v", line, wantErr)
		}
		if !reflect.DeepEqual(fast, want) {
			t.Fatalf("decode %q:\nfast %#v\njson %#v", line, fast, want)
		}
	}
	got, gotErr := decodeLedgerClaimLine(line)
	if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
		t.Fatalf("decode %q error: got %v want %v", line, gotErr, wantErr)
	}
	if wantErr == nil && !reflect.DeepEqual(got, want) {
		t.Fatalf("decode %q:\ngot  %#v\njson %#v", line, got, want)
	}
}

var ledgerClaimTestKeys = []string{
	"id", "seq", "entity", "predicate", "object", "valid_from", "confidence", "derivation",
	"provenance_lane", "claim_type", "canon_class", "qualifiers", "topic_refs", "promotion_basis",
	"evidence_refs", "supersedes", "visibility", "expires_at", "cooled_reason", "state",
	"review_refs", "confidence_delta", "created_at", "adjudication_operation_key",
}

func randomLedgerClaimLine(r *rand.Rand) string {
	good := r.Intn(3) > 0
	pick := func(values []string, valid int) string {
		if good && r.Intn(40) > 0 {
			return values[r.Intn(valid)]
		}
		return values[r.Intn(len(values))]
	}
	strs := []string{`""`, `"a"`, `"cl_7fde3c30c3e4"`, `"2026-12-14T17:38:03Z"`, `"~ !#$%&'()*+,-./"`, `"a\"b"`, `"a\\b"`, `"\u00e9"`, `"é"`, "\"a\tb\"", `null`, `1`}
	ints := []string{`0`, `-0`, `1`, `120279`, `-7`, `01`, `1.`, `.5`, `-`, `1e3`, `1.0`, `null`, `"1"`, `true`, `9223372036854775808`, `-9223372036854775808`}
	floats := []string{`0`, `-0`, `1`, `0.5`, `-2.25`, `1e3`, `1E-2`, `1e+2`, `3.14159265358979323846`, `01`, `1.`, `.5`, `-`, `1e400`, `1e-400`, `null`, `"1"`, `true`}
	lists := []string{`[]`, `["a"]`, `["ev_1","ev_2"]`, `null`, `["a",]`, `[1]`, `["a\"b"]`, `["é","b"]`, `{}`, `[ ]`, `nul`, `nullx`}
	maps := []string{`{}`, `{"domain":"x"}`, `{"domain":"x","scope":"y"}`, `null`, `{"a":"1","a":"2"}`, `{"a":1}`, `{"a":"é"}`, `[]`, `{"a":"1",}`, `{"a":null}`, `nul`}
	seps := []string{",", ",", ",", ",", ",", ",", ", ", ",,"}
	sep := func() string {
		if good && r.Intn(40) > 0 {
			return ","
		}
		return seps[r.Intn(len(seps))]
	}
	extra := []string{"ID", "Seq", "Object", "extra", "qualifiers"}
	var order []string
	for _, k := range ledgerClaimTestKeys {
		if r.Intn(3) > 0 {
			order = append(order, k)
		}
	}
	if r.Intn(4) == 0 {
		r.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	}
	if r.Intn(10) == 0 && len(order) > 0 {
		order = append(order, order[r.Intn(len(order))])
	}
	if r.Intn(10) == 0 {
		order = append(order, extra[r.Intn(len(extra))])
	}
	var b strings.Builder
	b.WriteString("{")
	for i, key := range order {
		if i > 0 {
			b.WriteString(sep())
		}
		fmt.Fprintf(&b, "%q:", key)
		switch key {
		case "seq", "Seq":
			b.WriteString(pick(ints, 5))
		case "confidence", "confidence_delta":
			b.WriteString(pick(floats, 9))
		case "topic_refs", "evidence_refs", "review_refs":
			b.WriteString(pick(lists, 4))
		case "qualifiers":
			b.WriteString(pick(maps, 4))
		default:
			b.WriteString(pick(strs, 5))
		}
	}
	b.WriteString("}")
	if r.Intn(20) == 0 {
		b.WriteString(" ")
	}
	return b.String()
}

func TestDecodeLedgerClaimLineMatchesEncodingJSON(t *testing.T) {
	for _, line := range ledgerClaimDecodeSeeds {
		assertLedgerClaimLineMatchesJSON(t, line)
	}
	r := rand.New(rand.NewSource(1))
	fast := 0
	for i := 0; i < 20000; i++ {
		line := randomLedgerClaimLine(r)
		if _, ok := decodeCanonicalLedgerClaimLine(line); ok {
			fast++
		}
		assertLedgerClaimLineMatchesJSON(t, line)
	}
	if fast < 1000 {
		t.Fatalf("only %d generated lines took the fast path", fast)
	}
	for _, line := range ledgerClaimDecodeSeeds[:4] {
		if _, ok := decodeCanonicalLedgerClaimLine(line); !ok {
			t.Fatalf("canonical line %q did not take the fast path", line)
		}
	}
}

func TestWrittenClaimLineTakesFastPath(t *testing.T) {
	claims := []Claim{
		{ID: "cl_a", Seq: 7, Entity: "e", Predicate: "decided", Object: "o", ValidFrom: "2026-12-14T00:00:00Z", Confidence: 0.85, Derivation: "extracted", ClaimType: "decision", Qualifiers: map[string]string{"domain": "d"}, PromotionBasis: "runtime_proof", EvidenceRefs: []string{"ev_1"}, Visibility: "operational", CreatedAt: "2026-12-14T00:00:00Z"},
		{ID: "cl_b", Seq: 8, ProvenanceLane: "lane", CanonClass: "c", TopicRefs: []string{"t"}, EvidenceRefs: []string{}, Supersedes: "cl_a", ExpiresAt: "x", CooledReason: "r", State: "needs_review", ReviewRefs: []string{"r1", "r2"}, ConfidenceDelta: -0.125, AdjudicationOperationKey: "k"},
		{ID: "cl_c"},
	}
	for _, claim := range claims {
		raw, err := json.Marshal(claim)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := decodeCanonicalLedgerClaimLine(string(raw))
		if !ok {
			t.Fatalf("written claim %s did not take the fast path", raw)
		}
		var want Claim
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("decode %s:\nfast %#v\njson %#v", raw, got, want)
		}
	}
}

func FuzzDecodeLedgerClaimLine(f *testing.F) {
	for _, line := range ledgerClaimDecodeSeeds {
		f.Add(line)
	}
	f.Fuzz(assertLedgerClaimLineMatchesJSON)
}

func decodeCurrentViewRows[T any](raw []byte, input string) ([]T, error) {
	lines := bytes.Split(raw, []byte{'\n'})
	out := make([]T, 0, len(lines))
	for index, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		out = out[:len(out)+1]
		if err := json.Unmarshal(line, &out[len(out)-1]); err != nil {
			return nil, fmt.Errorf("decode current-view %s row %d: %w", input, index+1, err)
		}
	}
	return out, nil
}

func validLedgerClaimLines(r *rand.Rand, n int) []string {
	var lines []string
	for len(lines) < n {
		line := randomLedgerClaimLine(r)
		var c Claim
		if json.Unmarshal([]byte(line), &c) == nil {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestDecodeCurrentViewClaimsMatchesGenericRows(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	lines := validLedgerClaimLines(r, 3000)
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
		"torn-tail":   []byte(b.String() + `{"seq":1,"id":"a"`),
		"syntax-only": []byte("{\"seq\":1}\n{nope}\n"),
	}
	for name, raw := range cases {
		got, gotErr := decodeCurrentViewClaims(raw, "claims")
		want, wantErr := decodeCurrentViewRows[Claim](raw, "claims")
		if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
			t.Fatalf("%s: error got %v want %v", name, gotErr, wantErr)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: decoded claims differ: got %d want %d", name, len(got), len(want))
		}
	}
}

func TestLoadClaimsRawMatchesGenericDecode(t *testing.T) {
	home := t.TempDir()
	s := &Store{home: home}
	if err := os.MkdirAll(filepath.Dir(s.claimsLog()), 0o755); err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(3))
	lines := validLedgerClaimLines(r, 800)
	for _, tail := range []string{"", "\n", "\n{\"id\":\"cl_torn\",\"seq\":9,\"enti", "\n{\"seq\":\"x\"}\n", "\n{\"seq\":\"x\"}\n" + lines[0]} {
		if err := os.WriteFile(s.claimsLog(), []byte(strings.Join(lines, "\n")+tail), 0o644); err != nil {
			t.Fatal(err)
		}
		got, gotErr := s.loadClaimsRaw()
		var want []Claim
		wantErr := readJSONL(s.claimsLog(), func(line []byte) error {
			var c Claim
			if err := json.Unmarshal(line, &c); err != nil {
				return err
			}
			want = append(want, c)
			return nil
		})
		if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
			t.Fatalf("tail %q: error got %v want %v", tail, gotErr, wantErr)
		}
		if gotErr == nil && !reflect.DeepEqual(got, want) {
			t.Fatalf("tail %q: loaded claims differ: got %d want %d", tail, len(got), len(want))
		}
	}
}

func BenchmarkDecodeCurrentViewClaims(b *testing.B) {
	var raw strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&raw, `{"id":"cl_%012x","seq":%d,"entity":"example-os","predicate":"decided","object":"The fix uses option A: build the index on one host only, do not copy it %d.","valid_from":"2026-06-29T01:04:19.937Z","confidence":0.7,"derivation":"deterministic","claim_type":"decision","qualifiers":{"domain":"index-fix-test"},"promotion_basis":"runtime_proof","evidence_refs":["ev_%012x"],"supersedes":"cl_%012x","visibility":"operational","created_at":"2026-06-29T01:04:19.937Z"}`+"\n", i, i+1, i, i, i/2)
	}
	data := []byte(raw.String())
	b.Run("fast", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := decodeCurrentViewClaims(data, "claims"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("encoding_json", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := decodeCurrentViewRows[Claim](data, "claims"); err != nil {
				b.Fatal(err)
			}
		}
	})
}
