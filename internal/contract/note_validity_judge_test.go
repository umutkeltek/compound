package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type judgeServer struct {
	mu       sync.Mutex
	bodies   []string
	requests []pickerRequest
	answer   func(model, user string) string
	status   func(model string) int
}

func (j *judgeServer) handler(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req pickerRequest
	_ = json.Unmarshal(raw, &req)
	j.mu.Lock()
	j.bodies = append(j.bodies, string(raw))
	j.requests = append(j.requests, req)
	answer, status := j.answer, j.status
	j.mu.Unlock()
	if status != nil {
		if code := status(req.Model); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
	}
	user := ""
	if len(req.Messages) > 1 {
		user = req.Messages[1].Content
	}
	content := `{"status":"current","replaced_by":[],"now_true":"","since":"","confidence":0.9}`
	if answer != nil {
		content = answer(req.Model, user)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}},
		"usage":   map[string]int{"prompt_tokens": 100, "completion_tokens": 20},
	})
}

func (j *judgeServer) sent() ([]pickerRequest, []string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]pickerRequest(nil), j.requests...), append([]string(nil), j.bodies...)
}

func (j *judgeServer) setAnswer(answer func(model, user string) string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.answer = answer
}

func writeDatedNote(t *testing.T, dir, file, kind, date, description, body string) string {
	t.Helper()
	name := strings.TrimSuffix(file, ".md")
	text := "---\nname: " + name + "\ndescription: " + description + "\nmetadata:\n  type: " + kind + "\n  modified: " + date + "\n---\n\n" + body + "\n"
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func judgeSection(url, companyA, companyB string) string {
	return fmt.Sprintf("  judges:\n    - base_url: %s/v1\n      model: judge-a\n      company: %s\n      effort: none\n    - base_url: %s/v1\n      model: judge-b\n      company: %s\n  min_confidence: 0.8\n", url, companyA, url, companyB)
}

func answerJSON(status string, replacedBy []string, nowTrue, since string, confidence float64) string {
	raw, _ := json.Marshal(map[string]any{"status": status, "replaced_by": replacedBy, "now_true": nowTrue, "since": since, "confidence": confidence})
	return string(raw)
}

func lineScan(ctx context.Context, text string) ([]SecretFinding, error) {
	var out []SecretFinding
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "sk-") {
			out = append(out, SecretFinding{Line: i + 1, ID: "test.key"})
		}
	}
	return out, nil
}

type judgeFixture struct {
	home, notes string
	server      *judgeServer
	url         string
	old, newer  string
}

func newJudgeFixture(t *testing.T) *judgeFixture {
	t.Helper()
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: [][]string{{"release", "ship"}, {"backup"}}}.handler))
	t.Cleanup(embedder.Close)
	home, notes := meaningTestHome(t, embedder.URL)
	f := &judgeFixture{home: home, notes: notes, server: &judgeServer{}}
	srv := httptest.NewServer(http.HandlerFunc(f.server.handler))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	f.old = writeDatedNote(t, notes, "acme-release-steps.md", "project", "2026-01-10", "acme release steps: bump the build and run the tests", "Run the release steps in order.")
	f.newer = writeDatedNote(t, notes, "acme-release-script.md", "project", "2026-02-20", "the acme release now runs from one script", "One script replaces the release steps.")
	writeDatedNote(t, notes, "garden-hose.md", "project", "2026-02-01", "garden hose notes", "unrelated")
	setValiditySection(t, home, judgeSection(f.url, "alpha-labs", "beta-labs"))
	return f
}

func (f *judgeFixture) build(t *testing.T) {
	t.Helper()
	buildMeaningIndex(t, f.home)
}

func (f *judgeFixture) judge(t *testing.T, opts NoteValidityJudgeOptions) (NoteValidityRunReport, error) {
	t.Helper()
	cfg, err := LoadMemoryNotesConfig(f.home)
	if err != nil {
		t.Fatal(err)
	}
	opts.Home, opts.Cwd, opts.Config, opts.Now = f.home, "/nonexistent/checkout", cfg, briefTestNow
	if opts.Scan == nil {
		opts.Scan = lineScan
	}
	return RunNoteValidityJudge(context.Background(), opts)
}

func (f *judgeFixture) verdict(t *testing.T, note string) NoteValidityRecord {
	t.Helper()
	l, err := LoadNoteValidityLedger(defaultLedger(f.home))
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := NoteFileHash(note)
	rec, ok := l.NewestForHash(note, hash)
	if !ok {
		t.Fatalf("no verdict for %s", note)
	}
	return rec
}

func bothSay(old, status string, replacedBy []string) func(model, user string) string {
	return func(model, user string) string {
		if strings.Contains(user, "NOTE "+filepath.Base(old)+" ") {
			return answerJSON(status, replacedBy, "one script runs the release", "2026-02-20", 0.92)
		}
		return answerJSON(NoteStatusCurrent, nil, "", "", 0.9)
	}
}

func TestTwoJudgesAgreeingRecordAReplacementTheBriefFollows(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	f.server.setAnswer(bothSay(f.old, NoteStatusReplaced, []string{"acme-release-script.md"}))
	report, err := f.judge(t, NoteValidityJudgeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.verdict(t, f.old)
	if rec.Status != NoteStatusReplaced || len(rec.ReplacedBy) != 1 || rec.ReplacedBy[0] != f.newer || rec.Since != "2026-02-20" || len(rec.Judges) != 2 {
		t.Fatalf("both judges said replaced: %+v", rec)
	}
	if report.Judged != 3 || report.Requests != 6 || report.Counts[NoteStatusReplaced] != 1 || report.PromptTokens != 600 {
		t.Fatalf("report: %+v", report)
	}
	reqs, _ := f.server.sent()
	for _, req := range reqs {
		if !strings.Contains(req.Messages[0].Content, "ONE VALUE AT A TIME") || req.ReasoningEffort == "" && req.Model == "judge-a" {
			t.Fatalf("instruction and effort: %+v", req)
		}
	}
	out := RenderOrientBrief(OrientBriefInput{HomePath: f.home, Input: validityTestInput, Pack: briefTestPack(), Now: briefTestNow})
	if !strings.Contains(out, "- acme-release-steps.md: [OUT OF DATE since 2026-02-20, see acme-release-script.md] ") {
		t.Fatalf("a judged verdict marks the note and points at the newer one; it never hides the note:\n%s", out)
	}
}

func TestOneJudgeReplacedTheOtherCurrentIsUnknownAndTheBriefIsUnchanged(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	before := RenderOrientBrief(OrientBriefInput{HomePath: f.home, Input: validityTestInput, Pack: briefTestPack(), Now: briefTestNow})
	f.server.setAnswer(func(model, user string) string {
		if model == "judge-a" && strings.Contains(user, "NOTE acme-release-steps.md ") {
			return answerJSON(NoteStatusReplaced, []string{"acme-release-script.md"}, "one script", "2026-02-20", 0.99)
		}
		return answerJSON(NoteStatusCurrent, nil, "", "", 0.9)
	})
	if _, err := f.judge(t, NoteValidityJudgeOptions{}); err != nil {
		t.Fatal(err)
	}
	if rec := f.verdict(t, f.old); rec.Status != NoteStatusUnknown {
		t.Fatalf("split judges: unknown, got %+v", rec)
	}
	after := RenderOrientBrief(OrientBriefInput{HomePath: f.home, Input: validityTestInput, Pack: briefTestPack(), Now: briefTestNow})
	if after != before {
		t.Fatalf("unknown never changes the brief:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

func TestCombineNoteVotesNeedsBothJudgesSure(t *testing.T) {
	vote := func(status string, conf float64) NoteValidityVote {
		return NoteValidityVote{Status: status, Confidence: conf, ReplacedBy: []string{"/n/b.md"}}
	}
	cases := []struct {
		a, b NoteValidityVote
		want string
	}{
		{vote(NoteStatusReplaced, 0.9), vote(NoteStatusReplaced, 0.85), NoteStatusReplaced},
		{vote(NoteStatusReplaced, 0.9), vote(NoteStatusReplaced, 0.7), NoteStatusCheck},
		{vote(NoteStatusEnded, 0.9), vote(NoteStatusEnded, 0.9), NoteStatusEnded},
		{vote(NoteStatusPartly, 0.9), vote(NoteStatusReplaced, 0.9), NoteStatusPartly},
		{vote(NoteStatusEnded, 0.9), vote(NoteStatusReplaced, 0.9), NoteStatusCheck},
		{vote(NoteStatusPartly, 0.5), vote(NoteStatusPartly, 0.6), NoteStatusCheck},
		{vote(NoteStatusPartly, 0.99), vote(NoteStatusCurrent, 0.1), NoteStatusUnknown},
		{vote(NoteStatusCurrent, 0.2), vote(NoteStatusCurrent, 0.3), NoteStatusCurrent},
		{vote(NoteStatusReplaced, 0.99), vote(NoteStatusCurrent, 0.99), NoteStatusUnknown},
		{vote(NoteStatusReplaced, 0.99), NoteValidityVote{Status: NoteStatusUnknown, Error: "judge unavailable"}, NoteStatusUnknown},
	}
	for i, c := range cases {
		rec := NoteValidityRecord{}
		combineNoteVotes(&rec, []NoteValidityVote{c.a, c.b}, 0.8)
		if rec.Status != c.want {
			t.Fatalf("case %d: %s + %s = %s, want %s", i, c.a.Status, c.b.Status, rec.Status, c.want)
		}
	}
}

func TestTwoJudgesOfOneCompanyAreRefusedBeforeAnyRequest(t *testing.T) {
	f := newJudgeFixture(t)
	for _, pair := range [][2]string{{"alpha-labs", "alpha-labs"}, {"zai", "z.ai"}, {"openai", "OpenAI"}} {
		setValiditySection(t, f.home, judgeSection(f.url, pair[0], pair[1]))
		_, err := f.judge(t, NoteValidityJudgeOptions{})
		if err == nil || !strings.Contains(err.Error(), "one company") {
			t.Fatalf("%v: refused, got %v", pair, err)
		}
	}
	setValiditySection(t, f.home, "  judges:\n    - base_url: "+f.url+"/v1\n      model: judge-a\n      company: alpha-labs\n")
	if _, err := f.judge(t, NoteValidityJudgeOptions{}); err == nil {
		t.Fatal("one judge is refused")
	}
	if reqs, _ := f.server.sent(); len(reqs) != 0 {
		t.Fatalf("no request before the judges are accepted, got %d", len(reqs))
	}
}

func TestAPersonalNoteAndSecretShapedTextNeverLeaveTheMachine(t *testing.T) {
	f := newJudgeFixture(t)
	writeDatedNote(t, f.notes, "owner-habits.md", "user", "2026-01-05", "acme release owner habits", "PERSONAL-MARKER about the owner")
	writeDatedNote(t, f.notes, "owner-habits-later.md", "user", "2026-02-25", "acme release owner habits now", "PERSONAL-LATER-MARKER")
	secretNote := writeDatedNote(t, f.notes, "deploy-token.md", "project", "2026-01-08", "acme release deploy token", "the deploy uses sk-abcdefghijklmnopqrstuvwxyz0123 SECRET-NOTE-MARKER")
	writeDatedNote(t, f.notes, "deploy-token-later.md", "project", "2026-02-26", "acme release deploy token rotated", "rotated to sk-zyxwvutsrqponmlkjihgfedcba9876 SECRET-NEIGHBOUR-MARKER")
	f.build(t)
	report, err := f.judge(t, NoteValidityJudgeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, bodies := f.server.sent()
	if len(bodies) == 0 {
		t.Fatal("the other notes are judged")
	}
	for _, body := range bodies {
		for _, marker := range []string{"PERSONAL-MARKER", "PERSONAL-LATER-MARKER", "owner-habits", "SECRET-NOTE-MARKER", "SECRET-NEIGHBOUR-MARKER", "sk-"} {
			if strings.Contains(body, marker) {
				t.Fatalf("%s left the machine:\n%s", marker, body)
			}
		}
	}
	rec := f.verdict(t, secretNote)
	if rec.Status != NoteStatusUnknown || !strings.Contains(rec.Evidence.Skipped, "secret-shaped") || len(rec.Judges) != 0 {
		t.Fatalf("a note with a secret-shaped text is recorded as not sent: %+v", rec)
	}
	if report.Personal != 2 || report.Withheld != 2 || report.WithheldNeighbor == 0 {
		t.Fatalf("report counts: %+v", report)
	}
}

func TestTheInstructionHoldsTheOneValueRuleAndCurrentKeepsTwoServers(t *testing.T) {
	f := newJudgeFixture(t)
	first := writeDatedNote(t, f.notes, "backup-server-north.md", "project", "2026-01-12", "acme release backup runs on the north server at 02:00", "north server backup")
	second := writeDatedNote(t, f.notes, "backup-server-south.md", "project", "2026-02-22", "acme release backup runs on the south server at 03:00", "south server backup")
	f.build(t)
	f.server.setAnswer(func(model, user string) string { return answerJSON(NoteStatusCurrent, nil, "", "", 0.9) })
	if _, err := f.judge(t, NoteValidityJudgeOptions{Note: first}); err != nil {
		t.Fatal(err)
	}
	reqs, _ := f.server.sent()
	if len(reqs) != 2 {
		t.Fatalf("one note, two judges: %d requests", len(reqs))
	}
	for _, req := range reqs {
		system, user := req.Messages[0].Content, req.Messages[1].Content
		for _, rule := range []string{"ONE VALUE AT A TIME", "Two notes about two different things (two servers", "both cannot be true at once", "A newer note that adds detail or agrees is not a replacement", "When unsure, answer current"} {
			if !strings.Contains(system, rule) {
				t.Fatalf("instruction lacks %q:\n%s", rule, system)
			}
		}
		if !strings.Contains(user, "### backup-server-south.md (dated 2026-02-22)") {
			t.Fatalf("the later note about the other server is a candidate:\n%s", user)
		}
	}
	if rec := f.verdict(t, first); rec.Status != NoteStatusCurrent {
		t.Fatalf("current: %+v", rec)
	}
	out := RenderOrientBrief(OrientBriefInput{HomePath: f.home, Input: Input{Cwd: "/nonexistent/checkout", Task: "acme release backup north south server"}, Pack: briefTestPack(), Now: briefTestNow})
	if !strings.Contains(out, "- backup-server-north.md: acme release backup runs on the north server") || !strings.Contains(out, "- backup-server-south.md: ") {
		t.Fatalf("current keeps both:\n%s", out)
	}
	_ = second
}

func TestAnUndoPinsCurrentUntilTheNoteChanges(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	f.server.setAnswer(bothSay(f.old, NoteStatusReplaced, []string{"acme-release-script.md"}))
	if _, err := f.judge(t, NoteValidityJudgeOptions{Note: f.old}); err != nil {
		t.Fatal(err)
	}
	if _, err := UndoNoteVerdict(defaultLedger(f.home), f.old, "", "x", briefTestNow); err == nil {
		t.Fatal("undo needs --by")
	}
	undo, err := UndoNoteVerdict(defaultLedger(f.home), f.old, "operator:test", "the steps still hold", time.Now())
	if err != nil || undo.Status != NoteStatusCurrent || undo.UndoOf == "" {
		t.Fatalf("undo: %v %+v", err, undo)
	}
	before, _ := f.server.sent()
	report, err := f.judge(t, NoteValidityJudgeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := f.server.sent()
	for _, req := range after[len(before):] {
		if strings.Contains(req.Messages[1].Content, "NOTE acme-release-steps.md ") {
			t.Fatalf("a pinned note is not judged again:\n%s", req.Messages[1].Content)
		}
	}
	if report.Pinned != 1 || f.verdict(t, f.old).UndoOf == "" {
		t.Fatalf("pinned: %+v", report)
	}
	out := RenderOrientBrief(OrientBriefInput{HomePath: f.home, Input: validityTestInput, Pack: briefTestPack(), Now: briefTestNow})
	if !strings.Contains(out, "- acme-release-steps.md: acme release steps") {
		t.Fatalf("undone note served as current:\n%s", out)
	}
	writeDatedNote(t, f.notes, "acme-release-steps.md", "project", "2026-01-10", "acme release steps: bump the build and run the tests", "Run the release steps in order. Edited.")
	if report, err = f.judge(t, NoteValidityJudgeOptions{Note: f.old}); err != nil || report.Judged != 1 || report.Pinned != 0 {
		t.Fatalf("a changed note is judged again: %v %+v", err, report)
	}
}

func TestASecondRunWithNothingChangedSendsNoRequest(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	if _, err := f.judge(t, NoteValidityJudgeOptions{}); err != nil {
		t.Fatal(err)
	}
	first, _ := f.server.sent()
	report, err := f.judge(t, NoteValidityJudgeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := f.server.sent()
	if len(first) == 0 || len(second) != len(first) || report.Unchanged != 3 || report.Requests != 0 {
		t.Fatalf("second run: %d then %d requests, %+v", len(first), len(second), report)
	}
	writeDatedNote(t, f.notes, "acme-release-later.md", "project", "2026-02-27", "acme release later note", "new neighbour")
	f.build(t)
	report, err = f.judge(t, NoteValidityJudgeOptions{})
	if err != nil || report.Judged == 0 {
		t.Fatalf("a new later neighbour makes the older notes judged again: %v %+v", err, report)
	}
}

func TestDryRunAndLimitSendNothingBeyondThePlan(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	ledger := t.TempDir()
	report, err := f.judge(t, NoteValidityJudgeOptions{DryRun: true, LedgerDir: ledger})
	if err != nil || len(report.Planned) != 3 || report.Planned[0] != f.old {
		t.Fatalf("dry run plans every note, oldest first: %v %+v", err, report)
	}
	if reqs, _ := f.server.sent(); len(reqs) != 0 {
		t.Fatalf("dry run sent %d requests", len(reqs))
	}
	if entries, _ := os.ReadDir(ledger); len(entries) != 0 {
		t.Fatal("dry run writes no record")
	}
	report, err = f.judge(t, NoteValidityJudgeOptions{OlderThanDays: 40, DryRun: true, LedgerDir: ledger})
	if err != nil || len(report.Planned) != 1 || report.Planned[0] != f.old {
		t.Fatalf("older than 40 days of 2026-03-04 is only the 2026-01 note: %v %+v", err, report)
	}
	report, err = f.judge(t, NoteValidityJudgeOptions{Limit: 1, LedgerDir: ledger})
	if err != nil || report.Judged != 1 || report.Requests != 2 {
		t.Fatalf("limit 1: %v %+v", err, report)
	}
}

func TestAFailingJudgeGivesUnknownANonZeroEndAndIsAskedAgain(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	f.server.status = func(model string) int {
		if model == "judge-b" {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}
	report, err := f.judge(t, NoteValidityJudgeOptions{})
	if err == nil || report.Failures != 3 || report.Judged != 3 {
		t.Fatalf("one judge failing: error and failures, %v %+v", err, report)
	}
	if rec := f.verdict(t, f.old); rec.Status != NoteStatusUnknown || rec.Judges[1].Error != "judge answered HTTP 500" {
		t.Fatalf("unknown with the reason: %+v", rec)
	}
	f.server.mu.Lock()
	f.server.status = nil
	f.server.mu.Unlock()
	report, err = f.judge(t, NoteValidityJudgeOptions{})
	if err != nil || report.Judged != 3 || report.Unchanged != 0 {
		t.Fatalf("a failed note is asked again: %v %+v", err, report)
	}
}

func TestMissingPathsNamedInTheNoteAreEvidence(t *testing.T) {
	f := newJudgeFixture(t)
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "tools", "kept"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tools", "kept", "run.sh"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	note := writeDatedNote(t, f.notes, "release-tool.md", "project", "2026-01-11", "acme release tool", "Run tools/gone/old.sh then tools/kept/run.sh; see https://example.invalid/a/b.html and other-repo/x/y.go and "+repo+"/tools/gone/abs.py")
	f.build(t)
	cfg, _ := LoadMemoryNotesConfig(f.home)
	report, err := RunNoteValidityJudge(context.Background(), NoteValidityJudgeOptions{Home: f.home, Cwd: "/nonexistent/checkout", RepoRoot: repo, Config: cfg, Now: briefTestNow, Note: note, Scan: lineScan})
	if err != nil || report.Judged != 1 {
		t.Fatalf("%v %+v", err, report)
	}
	rec := f.verdict(t, note)
	if strings.Join(rec.Evidence.MissingPaths, ",") != "tools/gone/old.sh,"+repo+"/tools/gone/abs.py" {
		t.Fatalf("missing paths: %v", rec.Evidence.MissingPaths)
	}
	reqs, _ := f.server.sent()
	if !strings.Contains(reqs[0].Messages[1].Content, "- tools/gone/old.sh") {
		t.Fatalf("missing path sent:\n%s", reqs[0].Messages[1].Content)
	}
}

func TestRedactSecretScannerReadsTheScanReport(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-redact")
	body := "#!/bin/sh\ninput=$(cat)\ncase \"$input\" in\n  *sk-*) printf '%s' '{\"findings\":[{\"id\":\"openai.key\",\"tier\":\"HIGH\",\"category\":\"secret\",\"line\":2},{\"id\":\"email\",\"tier\":\"MEDIUM\",\"category\":\"pii\",\"line\":1}],\"counts\":{},\"oversize\":false}'; exit 3;;\n  *) printf '%s' '{\"findings\":[],\"counts\":{},\"oversize\":false}'; exit 0;;\nesac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	scan := RedactSecretScanner(script)
	got, err := scan(context.Background(), "mail a@example.invalid\nkey sk-abc")
	if err != nil || len(got) != 1 || got[0].Line != 2 || got[0].ID != "openai.key" {
		t.Fatalf("one secret finding on line 2: %v %+v", err, got)
	}
	if got, err := scan(context.Background(), "plain"); err != nil || len(got) != 0 {
		t.Fatalf("clean: %v %+v", err, got)
	}
	if _, err := RedactSecretScanner(filepath.Join(dir, "absent"))(context.Background(), "x"); err == nil {
		t.Fatal("a missing scan command is an error, never a clean pass")
	}
}

func TestNoteJudgeRequestsCarryNoTemperature(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	if _, err := f.judge(t, NoteValidityJudgeOptions{}); err != nil {
		t.Fatal(err)
	}
	_, bodies := f.server.sent()
	if len(bodies) == 0 {
		t.Fatal("no judge request was sent")
	}
	for i, body := range bodies {
		var req map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		if temperature, ok := req["temperature"]; ok {
			t.Fatalf("judge request %d of %d carries temperature %s; temperature 0 belongs to the note picker alone", i+1, len(bodies), temperature)
		}
	}
}
