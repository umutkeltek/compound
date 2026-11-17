package ask

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/mem"
	"compound/internal/policy"
)

// recordingRunner records every line ask asks it to run.
type recordingRunner struct {
	calls  [][]string
	stdout string
	block  bool
}

func (r *recordingRunner) Run(ctx context.Context, argv []string) ([]byte, []byte, int, error) {
	r.calls = append(r.calls, append([]string(nil), argv...))
	if r.block {
		<-ctx.Done()
		return nil, nil, -1, ctx.Err()
	}
	return []byte(r.stdout), nil, 0, nil
}

// oneEntry builds a single-entry catalog whose one example is the question,
// so the match is certain and only the run guard decides.
func oneEntry(line string, run bool, question string) Catalog {
	argv := strings.Fields(line)
	return Catalog{SchemaVersion: CatalogSchemaVersion, Entries: []Entry{{
		ID: argv[1], Command: argv[1], Line: line, Run: run, Summary: "test entry",
		Questions: []string{question, question},
	}}}
}

// syntheticRegistry admits one command per admission class, plus a read
// command whose one subcommand and one flag are governed.
func syntheticRegistry() policy.FirstPartyCommandCatalog {
	return policy.NewFirstPartyCommandCatalogFromSpecs(map[string]policy.FirstPartyCommandSpec{
		"peek":   policy.NewFirstPartyCommandSpec(policy.FirstPartyCommandRead),
		"change": policy.NewFirstPartyCommandSpec(policy.FirstPartyCommandGoverned),
		"held":   policy.NewFirstPartyCommandSpec(policy.FirstPartyCommandHold),
		"setup":  policy.NewFirstPartyCommandSpec(policy.FirstPartyCommandInstall),
		"mixed": policy.NewFirstPartyCommandSpec(policy.FirstPartyCommandRead).
			WithSubcommand("write", policy.FirstPartyCommandGoverned).
			WithSubcommandFlag("list", "--apply", policy.FirstPartyCommandGoverned),
	})
}

// ask must never run a line the registry does not admit as read-only, even
// when the catalog wrongly marks it safe. The read control proves the runner
// is reachable, so the refusals are not vacuous.
func TestAskNeverRunsALineTheRegistryDoesNotAdmitAsRead(t *testing.T) {
	admission := CatalogAdmission(syntheticRegistry())
	for _, tc := range []struct {
		line    string
		wantRun bool
	}{
		{"compound peek", true},
		{"compound mixed list", true},
		{"compound change", false},
		{"compound held", false},
		{"compound setup", false},
		{"compound mixed write", false},
		{"compound mixed list --apply", false},
		{"compound unknown", false},
	} {
		runner := &recordingRunner{stdout: "ok"}
		q := "zzq frob " + strings.ReplaceAll(tc.line, " ", " zz")
		c := oneEntry(tc.line, true, q)
		ans := Ask(c, NewMatcher(c, nil, nil), q, Options{Run: true, Admission: admission, Runner: runner})
		if ans.Entry == "" {
			t.Fatalf("%s: question did not match its own entry", tc.line)
		}
		ran := len(runner.calls) > 0
		if ran != tc.wantRun || ans.Ran != tc.wantRun {
			t.Fatalf("%s: ran=%v (calls %v), want %v; reason %q", tc.line, ans.Ran, runner.calls, tc.wantRun, ans.NotRunReason)
		}
		if !ran && (ans.Status != StatusCommand || ans.Command != tc.line) {
			t.Fatalf("%s: a refused line must be printed: %+v", tc.line, ans)
		}
		if ran && strings.Join(runner.calls[0], " ") != tc.line {
			t.Fatalf("%s: ran %v", tc.line, runner.calls[0])
		}
	}
}

func TestAskRunGuards(t *testing.T) {
	admission := CatalogAdmission(syntheticRegistry())
	cases := []struct {
		name string
		c    Catalog
		opts Options
		want string
	}{
		{"caller said --run=false", oneEntry("compound peek", true, "zzq peek"), Options{Run: false, Admission: admission}, "--run=false"},
		{"catalog does not mark it safe", oneEntry("compound peek", false, "zzq peek"), Options{Run: true, Admission: admission}, "does not mark"},
		{"slot not filled", oneEntry("compound peek {product}", true, "zzq peek"), Options{Run: true, Admission: admission}, "names no product"},
		{"no registry", oneEntry("compound peek", true, "zzq peek"), Options{Run: true}, "no command registry"},
		{"never itself", oneEntry("compound ask --list", true, "zzq peek"), Options{Run: true, Admission: func([]string) policy.FirstPartyCommandAdmission { return policy.FirstPartyCommandRead }}, "not a compound command ask may run"},
	}
	for _, tc := range cases {
		runner := &recordingRunner{}
		tc.opts.Runner = runner
		ans := Ask(tc.c, NewMatcher(tc.c, nil, nil), "zzq peek", tc.opts)
		if len(runner.calls) != 0 || ans.Ran || !strings.Contains(ans.NotRunReason, tc.want) {
			t.Errorf("%s: calls=%v reason=%q", tc.name, runner.calls, ans.NotRunReason)
		}
	}
}

func TestAskTrimsTheAnswerAndTimesOut(t *testing.T) {
	admission := CatalogAdmission(syntheticRegistry())
	c := oneEntry("compound peek", true, "zzq peek")
	long := strings.Repeat("a line of output that goes on\n", 200)
	ans := Ask(c, NewMatcher(c, nil, nil), "zzq peek", Options{Run: true, Admission: admission, Runner: &recordingRunner{stdout: long}})
	if !ans.Truncated || len(ans.Text) > MaxAnswerBytes+80 || !strings.Contains(ans.Text, "more bytes; run the command") {
		t.Fatalf("answer not trimmed: %d bytes truncated=%v", len(ans.Text), ans.Truncated)
	}
	saved := RunTimeout
	RunTimeout = 50 * time.Millisecond
	defer func() { RunTimeout = saved }()
	ans = Ask(c, NewMatcher(c, nil, nil), "zzq peek", Options{Run: true, Admission: admission, Runner: &recordingRunner{block: true}})
	if ans.Ran || ans.Status != StatusCommand || !strings.Contains(ans.NotRunReason, "did not finish") {
		t.Fatalf("a slow command must fall back to printing it: %+v", ans)
	}
}

// A long answer to a question that names a thing keeps the lines about that
// thing (with the indented lines under them) instead of the first bytes.
func TestLongAnswerFocusesOnTheNamedThing(t *testing.T) {
	admission := CatalogAdmission(syntheticRegistry())
	c := oneEntry("compound peek", true, "zzq peek")
	var b strings.Builder
	b.WriteString("# door map\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "- PASS door%02d: fine\n    use: tool%02d --flag\n", i, i)
	}
	b.WriteString("- FAIL gpu-box: down since noon\n    use: wake gpu-box\n- PASS last: fine\n")
	m := NewMatcher(c, NewNameIndex(testNames), nil)
	ans := Ask(c, m, "zzq peek gpu-box", Options{Run: true, Admission: admission, Runner: &recordingRunner{stdout: b.String()}})
	if ans.Text != "- FAIL gpu-box: down since noon\n    use: wake gpu-box" || ans.Truncated || !strings.Contains(ans.Focus, "gpu box") {
		t.Fatalf("focus = %q text =\n%s", ans.Focus, ans.Text)
	}
	// Without a name the answer is the trimmed head, not a focus.
	ans = Ask(c, m, "zzq peek", Options{Run: true, Admission: admission, Runner: &recordingRunner{stdout: b.String()}})
	if ans.Focus != "" || !ans.Truncated || !strings.HasPrefix(ans.Text, "# door map") {
		t.Fatalf("unfocused answer = %q truncated=%v", ans.Focus, ans.Truncated)
	}
}

func TestFreshComesFromTheDataTimestamp(t *testing.T) {
	homePath := t.TempDir()
	writeFile(t, homePath, InventorySnapshotFile, `{"observation":{"observed_at":"2026-01-02T03:04:05Z","resources":[]}}`)
	now := time.Date(2026, 1, 2, 9, 4, 5, 0, time.UTC)
	e := Entry{Fresh: Fresh{File: InventorySnapshotFile, Key: "observation.observed_at", What: "inventory"}}
	got := freshness(homePath, e, false, now)
	if got.At != "2026-01-02T03:04:05Z" || !strings.Contains(got.Text, "inventory observed 2026-01-02T03:04:05Z (6.0 h ago)") {
		t.Fatalf("fresh = %+v", got)
	}
	if got := freshness(homePath, Entry{}, true, now); got.Text != "live at 2026-01-02T09:04:05Z" {
		t.Fatalf("live fresh = %+v", got)
	}
	missing := Entry{Fresh: Fresh{File: "observed/none.json", Key: "x", What: "thing"}}
	if got := freshness(homePath, missing, true, now); !strings.Contains(got.Text, "age unknown") {
		t.Fatalf("missing source must say unknown, got %+v", got)
	}
}

func TestMissIsLoggedWithNearestEntriesAndHarness(t *testing.T) {
	homePath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homePath, "observed"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	opts := Options{Home: homePath, Harness: "test-harness", Now: func() time.Time { return now }}
	for i := 0; i < 2; i++ {
		var out, errOut bytes.Buffer
		code := Main([]string{"what is the weather in paris tomorrow"}, &out, &errOut, opts)
		text := out.String()
		if code != 1 || !strings.Contains(text, "no answer; the miss is logged") || !strings.Contains(text, "command: none") || !strings.Contains(text, "fresh: ") {
			t.Fatalf("exit %d\n%s%s", code, text, errOut.String())
		}
		if n := strings.Count(text, "\n  0."); n != 3 {
			t.Fatalf("want 3 nearest entries, got %d:\n%s", n, text)
		}
	}
	f, err := os.Open(filepath.Join(homePath, filepath.FromSlash(MissLogFile)))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []Miss
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var m Miss
		if err := json.Unmarshal(scanner.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, m)
	}
	if len(lines) != 2 {
		t.Fatalf("want 2 appended lines, got %d", len(lines))
	}
	m := lines[1]
	if m.Question != "what is the weather in paris tomorrow" || m.Harness != "test-harness" || m.Time != "2026-01-02T03:04:05Z" || len(m.Candidates) != 3 || m.Candidates[0].Command == "" {
		t.Fatalf("miss line = %+v", m)
	}
	// An answered question writes nothing.
	var out bytes.Buffer
	if code := Main([]string{"--run=false", "which scheduled jobs exist"}, &out, &out, opts); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	if data, _ := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(MissLogFile))); strings.Count(string(data), "\n") != 2 {
		t.Fatalf("an answer must not add a miss line:\n%s", data)
	}
}

// Private names come only from the home: the product registry (display
// names in entity aliases, separators folded by the registry), the inventory,
// the door map and the private names file. Invented names only.
func TestNamesComeFromTheHome(t *testing.T) {
	homePath := t.TempDir()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := home.Init(homePath, "test", now); err != nil {
		t.Fatal(err)
	}
	store, err := mem.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegisterEntity(mem.Entity{Slug: "product:lantern-ledger", Kind: "product", Aliases: []string{"Lantern Ledger"}}, now); err != nil {
		t.Fatal(err)
	}
	writeFile(t, homePath, InventorySnapshotFile, `{"observation":{"observed_at":"2026-01-02T03:00:00Z","resources":[
		{"id":"host:boxcar","kind":"host","label":"boxcar / gpu-box (synthetic, LAN)"},
		{"id":"repo:x","kind":"repo","label":"not a machine"}]}}`)
	writeFile(t, homePath, DoorMapFile, `{"doors":[{"door":"worker"}]}`)
	writeFile(t, homePath, PrivateNamesFile, "schema_version: compound.ask_names.v0.1\nnames:\n  - {id: product:quill, kind: product, spellings: [Quill Notes]}\naliases:\n  - {entry: schedule.list, phrases: [zork frobnicate]}\n")
	names, aliases, problems := HomeNames(homePath)
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	want := map[string]string{"product:lantern-ledger": KindProduct, "product:quill": KindProduct, "host:boxcar": KindMachine, "worker": KindDoor}
	for _, n := range names {
		if want[n.ID] == n.Kind {
			delete(want, n.ID)
		}
		if n.ID == "repo:x" {
			t.Fatalf("a repo is not a machine: %+v", n)
		}
	}
	if len(want) != 0 || len(aliases) != 1 {
		t.Fatalf("missing names %v; aliases %v; got %+v", want, aliases, names)
	}
	// End to end through the CLI face: the registry's display name and a
	// joined spelling both fill the slot with the product id.
	for _, q := range []string{"what did LanternLedger sell this week", "what did lantern ledger sell this week"} {
		var out bytes.Buffer
		code := Main([]string{"--run=false", q}, &out, &out, Options{Home: homePath, Now: func() time.Time { return now }})
		if code != 0 || !strings.Contains(out.String(), "command: compound product growth --product product:lantern-ledger --window 7") {
			t.Fatalf("%q: exit %d\n%s", q, code, out.String())
		}
	}
	var out bytes.Buffer
	if code := Main([]string{"--run=false", "what breaks if gpu-box goes down"}, &out, &out, Options{Home: homePath}); code != 0 ||
		!strings.Contains(out.String(), "command: compound system impact host:boxcar") ||
		!strings.Contains(out.String(), "fresh: inventory observed 2026-01-02T03:00:00Z") {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
	// A broken private file is reported, never fatal.
	writeFile(t, homePath, PrivateNamesFile, "schema_version: wrong\n")
	if _, _, problems := HomeNames(homePath); len(problems) != 1 {
		t.Fatalf("want the broken private file reported, got %v", problems)
	}
}

func TestSlotNeverTakesAFlagLikeName(t *testing.T) {
	e := Entry{Command: "system", Line: "compound system depends {thing}"}
	argv, ok := fillSlot(e, []FoundName{{ID: "--steal", Kind: KindMachine}, {ID: "host:ok", Kind: KindMachine}})
	if !ok || argv[3] != "host:ok" {
		t.Fatalf("argv = %v", argv)
	}
	if _, ok := fillSlot(e, []FoundName{{ID: "-rf", Kind: KindProduct}}); ok {
		t.Fatal("a flag-like id must never fill a slot")
	}
}

func writeFile(t *testing.T, homePath, rel, body string) {
	t.Helper()
	path := filepath.Join(homePath, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
