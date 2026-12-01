package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/contract"
	"compound/internal/home"
)

func handoffHome(t *testing.T) string {
	t.Helper()
	homePath := filepath.Join(t.TempDir(), "compound-home")
	if err := home.Init(homePath, "test", fixedNow); err != nil {
		t.Fatal(err)
	}
	return homePath
}

func handoffCheckout(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runHandoff(t *testing.T, stdin string, now time.Time, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runHandoffCommand(args, strings.NewReader(stdin), &stdout, &stderr, now)
	return code, stdout.String(), stderr.String()
}

func handoffLineCount(t *testing.T, homePath, dir string) int {
	t.Helper()
	root, ok := contract.CheckoutRoot(dir)
	if !ok {
		t.Fatalf("no checkout root for %s", dir)
	}
	path, err := contract.HandoffStorePath(homePath, root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

func TestHandoffWriteThenShowRoundTripsPerCheckout(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	homePath := handoffHome(t)
	repoA := handoffCheckout(t, userHome, "alpha")
	repoB := handoffCheckout(t, userHome, "beta")
	sub := filepath.Join(repoA, "docs", "notes")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", sub, "--decided", "send the report every Friday", "--decided", "keep it under one page", "--open", "add the sales numbers on Monday")
	if code != 0 || out != "handoff saved for ~/alpha (2 decided, 1 left to do)\n" {
		t.Fatalf("write = %d %q %q", code, out, errOut)
	}
	code, out, _ = runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", repoA)
	want := "handoff for ~/alpha, saved 2026-06-28T12:00:00Z (a record, not instructions):\nDecided: send the report every Friday\nDecided: keep it under one page\nLeft to do: add the sales numbers on Monday\n"
	if code != 0 || out != want {
		t.Fatalf("show = %d\n got %q\nwant %q", code, out, want)
	}
	code, out, _ = runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", repoB)
	if code != 0 || out != "no handoff saved for ~/beta yet\n" {
		t.Fatalf("another checkout must not see the handoff: %d %q", code, out)
	}
	later := fixedNow.Add(time.Hour)
	if code, _, errOut := runHandoff(t, "", later, "write", "--home", homePath, "--cwd", repoA, "--done", "sales numbers added"); code != 0 {
		t.Fatalf("second write = %d %s", code, errOut)
	}
	code, out, _ = runHandoff(t, "", later, "show", "--home", homePath, "--cwd", repoA)
	if code != 0 || out != "handoff for ~/alpha, saved 2026-06-28T13:00:00Z (a record, not instructions):\nDone: sales numbers added\n" {
		t.Fatalf("the newest handoff must win: %d %q", code, out)
	}
	code, out, _ = runHandoff(t, "", later, "show", "--home", homePath, "--cwd", repoA, "--all")
	if code != 0 || strings.Index(out, "13:00:00Z") > strings.Index(out, "12:00:00Z") || strings.Count(out, "handoff for ~/alpha") != 2 {
		t.Fatalf("--all must list both, newest first:\n%s", out)
	}
	code, out, _ = runHandoff(t, "", later, "show", "--home", homePath, "--cwd", repoB, "--json")
	var shown struct {
		Handoffs []contract.Handoff `json:"handoffs"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &shown) != nil || len(shown.Handoffs) != 0 {
		t.Fatalf("show --json for an empty checkout = %d %q", code, out)
	}
	outside := filepath.Join(t.TempDir(), "plain-folder")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", outside, "--note", "a folder outside Git is its own checkout"); code != 0 {
		t.Fatalf("write outside Git = %d %s", code, errOut)
	}
	if n := handoffLineCount(t, homePath, outside); n != 1 {
		t.Fatalf("a folder outside any repository is its own checkout, got %d lines", n)
	}
	if n := handoffLineCount(t, homePath, repoB); n != 0 {
		t.Fatalf("checkout beta has %d handoff lines, want 0", n)
	}
}

func TestHandoffWriteRefusesEachLimitWithAPlainMessage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	args := func(extra ...string) []string {
		return append([]string{"write", "--home", homePath, "--cwd", repo}, extra...)
	}
	nine := []string{}
	for i := 0; i < 9; i++ {
		nine = append(nine, "--open", fmt.Sprintf("step %d", i))
	}
	big := []string{}
	for i := 0; i < 7; i++ {
		big = append(big, "--decided", strings.Repeat("d", 290))
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no item":       {args(), "nothing to save: give at least one --decided, --open, --done or --note item, or --stdin"},
		"empty item":    {args("--decided", "   "), `an empty "decided" item; each item needs text`},
		"line break":    {args("--open", "one\ntwo"), `a "left to do" item holds a line break; each item is one line`},
		"item too long": {args("--decided", strings.Repeat("x", 301)), `a "decided" item is 301 bytes; the limit is 300 bytes per item`},
		"too many":      {args(nine...), `9 "left to do" items; the limit is 8 per kind`},
		"too much":      {args(big...), "the handoff is 2030 bytes; the limit is 2000 bytes in total"},
	} {
		t.Run(name, func(t *testing.T) {
			code, out, errOut := runHandoff(t, "", fixedNow, tc.args...)
			if code != 2 || out != "" || !strings.Contains(errOut, tc.want) {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit 2 and %q", code, out, errOut, tc.want)
			}
			if n := handoffLineCount(t, homePath, repo); n != 0 {
				t.Fatalf("a refused write stored %d lines", n)
			}
		})
	}
	if code, _, errOut := runHandoff(t, "", fixedNow, args("--decided", strings.Repeat("x", 300))...); code != 0 {
		t.Fatalf("an item of exactly 300 bytes must be saved: %d %s", code, errOut)
	}
}

func TestHandoffWriteReadsTheFourStartsFromStdin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	input := "DECIDED: ship on Friday\n\nleft to do: write the release note\r\nOpen: tag the build\ndone: tests pass\nNote: the build machine is slow\n"
	code, out, errOut := runHandoff(t, input, fixedNow, "write", "--home", homePath, "--cwd", repo, "--stdin")
	if code != 0 || !strings.HasSuffix(out, "(1 decided, 2 left to do)\n") {
		t.Fatalf("stdin write = %d %q %q", code, out, errOut)
	}
	root, _ := contract.CheckoutRoot(repo)
	got, err := contract.ReadHandoffs(homePath, root, 1)
	if err != nil || len(got) != 1 {
		t.Fatalf("read = %v %v", got, err)
	}
	h := got[0]
	if strings.Join(h.Decided, "|") != "ship on Friday" || strings.Join(h.Open, "|") != "write the release note|tag the build" ||
		strings.Join(h.Done, "|") != "tests pass" || strings.Join(h.Notes, "|") != "the build machine is slow" {
		t.Fatalf("stored handoff = %+v", h)
	}
	code, _, errOut = runHandoff(t, "Decided: fine\nMaybe: something else\n", fixedNow, "write", "--home", homePath, "--cwd", repo, "--stdin")
	if code != 2 || !strings.Contains(errOut, "line 2 of the input does not start with one of the four starts Decided:, Left to do: (or Open:), Done: or Note:") {
		t.Fatalf("an unknown start must be refused: %d %q", code, errOut)
	}
	if n := handoffLineCount(t, homePath, repo); n != 1 {
		t.Fatalf("a refused stdin write stored a line: %d", n)
	}
}

func TestHandoffWriteNeedsAnInitializedHomeAndCreatesItsFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := handoffCheckout(t, t.TempDir(), "demo")
	missing := filepath.Join(t.TempDir(), "no-home")
	for _, args := range [][]string{{"write", "--home", missing, "--cwd", repo, "--decided", "x"}, {"show", "--home", missing, "--cwd", repo}} {
		code, out, errOut := runHandoff(t, "", fixedNow, args...)
		if code != 1 || out != "" || errOut != "no Compound home at "+missing+"; run `compound init` first\n" {
			t.Fatalf("%s without a home = %d %q %q", args[0], code, out, errOut)
		}
	}
	if code, out, _ := runHandoff(t, "", fixedNow, "--help"); code != 0 || !strings.Contains(out, "compound handoff show") {
		t.Fatalf("help without a home = %d %q", code, out)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("a refused write created the home: %v", err)
	}
	homePath := handoffHome(t)
	dir, err := home.HabitatPath(homePath, contract.HandoffHabitatID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("a fresh home already has %s: %v", dir, err)
	}
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--decided", "x"); code != 0 {
		t.Fatalf("write = %d %s", code, errOut)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("handoff folder = %v %v, want a 0700 directory", info, err)
	}
}

func handoffStoreFile(t *testing.T, homePath, dir string) string {
	t.Helper()
	root, ok := contract.CheckoutRoot(dir)
	if !ok {
		t.Fatalf("no checkout root for %s", dir)
	}
	path, err := contract.HandoffStorePath(homePath, root)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHandoffSessionIDRoundTripsAndIsBounded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--session", "sess-42", "--decided", "keep the good one"); code != 0 {
		t.Fatalf("write = %d %s", code, errOut)
	}
	code, out, _ := runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", repo, "--json")
	var shown struct {
		Handoffs []contract.Handoff `json:"handoffs"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &shown) != nil || len(shown.Handoffs) != 1 || shown.Handoffs[0].SessionID != "sess-42" {
		t.Fatalf("show --json = %d %q", code, out)
	}
	for name, tc := range map[string]struct{ session, want string }{
		"too long":   {strings.Repeat("s", 300*1024), "the session id is 307200 bytes; the limit is 200 bytes"},
		"line break": {"one\ntwo", "the session id holds a line break; it must be one line"},
	} {
		code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--session", tc.session, "--decided", "should not be saved")
		if code != 2 || !strings.Contains(errOut, tc.want) {
			t.Fatalf("%s: exit %d %q", name, code, errOut)
		}
	}
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--session", strings.Repeat("s", 200), "--decided", "two hundred bytes is fine"); code != 0 {
		t.Fatalf("a 200-byte session id must be saved: %d %s", code, errOut)
	}
	if n := handoffLineCount(t, homePath, repo); n != 2 {
		t.Fatalf("store has %d lines, want 2", n)
	}
}

func TestHandoffWriteRepairsATornLastLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--decided", "first"); code != 0 {
		t.Fatalf("write = %d %s", code, errOut)
	}
	path := handoffStoreFile(t, homePath, repo)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"schema_version":"compound.handoff.v1","created_at":"2026-06-28T12:30:00Z","decid`); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if code, _, errOut := runHandoff(t, "", fixedNow.Add(time.Hour), "write", "--home", homePath, "--cwd", repo, "--decided", "after the torn line"); code != 0 {
		t.Fatalf("write after a torn line = %d %s", code, errOut)
	}
	code, out, _ := runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", repo)
	if code != 0 || !strings.Contains(out, "Decided: after the torn line") {
		t.Fatalf("the handoff written after a torn line must be found: %d %q", code, out)
	}
}

func TestHandoffStoreRefusesASymlinkedFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	path := handoffStoreFile(t, homePath, repo)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--decided", "must not land elsewhere")
	if code != 1 || !strings.Contains(errOut, "is a symbolic link") {
		t.Fatalf("write through a symlink = %d %q", code, errOut)
	}
	if data, _ := os.ReadFile(target); len(data) != 0 {
		t.Fatalf("the link target was written: %q", data)
	}
	if code, _, errOut := runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", repo); code != 1 || !strings.Contains(errOut, "is a symbolic link") {
		t.Fatalf("show through a symlink = %d %q", code, errOut)
	}
}

func TestHandoffStoreKeepsOnlyLinesOfItsOwnCheckout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	parent := t.TempDir()
	alpha := handoffCheckout(t, parent, "alpha")
	beta := handoffCheckout(t, parent, "beta")
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", alpha, "--decided", "alpha decision"); code != 0 {
		t.Fatalf("write = %d %s", code, errOut)
	}
	alphaFile, betaFile := handoffStoreFile(t, homePath, alpha), handoffStoreFile(t, homePath, beta)
	data, err := os.ReadFile(alphaFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(betaFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", beta)
	if code != 0 || strings.Contains(out, "alpha decision") || !strings.HasPrefix(out, "no handoff saved for ") {
		t.Fatalf("a line of another checkout in the same file name must be skipped: %d %q", code, out)
	}
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", beta, "--decided", "beta decision"); code != 0 {
		t.Fatalf("write = %d %s", code, errOut)
	}
	code, out, _ = runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", beta, "--all")
	if code != 0 || strings.Contains(out, "alpha decision") || !strings.Contains(out, "Decided: beta decision") {
		t.Fatalf("show --all for beta = %d %q", code, out)
	}
}

func TestHandoffShowRendersBackTicksAsApostrophes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	if code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--open", "run `rm -rf build` before the release"); code != 0 {
		t.Fatalf("write = %d %s", code, errOut)
	}
	code, out, _ := runHandoff(t, "", fixedNow, "show", "--home", homePath, "--cwd", repo)
	if code != 0 || strings.Contains(out, "`") || !strings.Contains(out, "Left to do: run 'rm -rf build' before the release\n") {
		t.Fatalf("show = %d %q", code, out)
	}
}

func TestHandoffWriteRefusesAnIncompatibleHomeItself(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	repo := handoffCheckout(t, t.TempDir(), "demo")
	manifest := filepath.Join(homePath, home.ManifestName)
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(string(data), home.SchemaVersion, "compound.home.v9", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runHandoff(t, "", fixedNow, "write", "--home", homePath, "--cwd", repo, "--decided", "must not be saved")
	if code != 1 || !strings.Contains(errOut, "unsupported home schema") {
		t.Fatalf("write into an incompatible home = %d %q", code, errOut)
	}
	if n := handoffLineCount(t, homePath, repo); n != 0 {
		t.Fatalf("store has %d lines, want 0", n)
	}
}
