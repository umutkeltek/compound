package contract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

func TestBareFollowUpRecognizesOnlyMessagesThatNameNoTask(t *testing.T) {
	for _, msg := range []string{"what about now?", "And now?", "any update?", "status?", "is it done yet", "how is it going dude", "ne oldu?", "şimdi ne durumda", "continue", "<system-reminder>ctx</system-reminder> what about now?"} {
		if !BareFollowUp(msg) {
			t.Errorf("%q names no task and must count as a bare follow-up", msg)
		}
	}
	for _, msg := range []string{"", "what about the lantern price test now?", "fix the login bug", "/compact", "now check the harbor build logs please", strings.Repeat("what about now ", 10)} {
		if BareFollowUp(msg) {
			t.Errorf("%q names a task or is not a follow-up and must not count as a bare follow-up", msg)
		}
	}
}

func TestFollowUpJoinsTheAskToItsLiveWorkOwnerAndState(t *testing.T) {
	root := t.TempDir()
	homePath, repo := filepath.Join(root, "home"), filepath.Join(root, "repo")
	for _, dir := range []string{homePath, repo} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	store, err := work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Create(work.CreateInput{Owner: "fixture", SuccessPredicate: "the lantern price record exists", State: "ready"}, briefTestNow.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[{"roots":[%q],"asked_at":"2026-03-04T11:00:00Z","words":"set the lantern price","chat":"Lantern price","state":"finished","work_ids":[%q,"work_gone_example"],"row":"I-7"}]}`, repo, w.ID))
	f := FollowUpFor(homePath, repo, "what about now?", briefTestNow)
	if len(f.Asks) != 1 || len(f.Asks[0].Work) != 2 || f.Asks[0].Work[0].State != "ready" || !f.Asks[0].Work[1].Missing {
		t.Fatalf("the ask must carry the live state of its work and mark a work id with no record: %+v", f.Asks)
	}
	out := f.Render()
	for _, want := range []string{"work " + w.ID + " is ready", "work_gone_example (no such work record here)", "tracked as I-7", "chat finished"} {
		if !strings.Contains(out, want) {
			t.Fatalf("render must name %q:\n%s", want, out)
		}
	}
	if f.Stale != "" {
		t.Fatalf("a fresh record must not be called stale: %q", f.Stale)
	}
}

func TestFollowUpFromALinkedWorktreeFindsTheAsksOfItsMainCheckout(t *testing.T) {
	root := t.TempDir()
	homePath, main, linked := filepath.Join(root, "home"), filepath.Join(root, "repos", "lantern"), filepath.Join(root, "worktrees", "lantern", "t3-feature")
	for _, dir := range []string{homePath, filepath.Join(main, ".git", "worktrees", "t3-feature"), filepath.Join(linked, "sub")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: "+filepath.Join(main, ".git", "worktrees", "t3-feature")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[
{"roots":[%q],"asked_at":"2026-03-04T11:00:00Z","words":"newest ask in the main checkout","chat":"Main"},
{"roots":[%q,%q],"asked_at":"2026-03-04T09:00:00Z","words":"ask made in this very worktree","chat":"Worktree"}]}`, main, main, linked))
	f := FollowUpFor(homePath, filepath.Join(linked, "sub"), "any update?", briefTestNow)
	if len(f.Asks) != 2 || f.Asks[0].Words != "ask made in this very worktree" || f.Asks[1].Words != "newest ask in the main checkout" {
		t.Fatalf("the worktree's own ask must come first, then the main checkout's: %+v", f.Asks)
	}
}

func TestFollowUpPrefersTheNewerAskOverAnOlderOneInANestedFolder(t *testing.T) {
	homePath, parent := t.TempDir(), t.TempDir()
	nested := filepath.Join(parent, "ios")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[
{"roots":[%q],"asked_at":"2026-02-24T10:00:00Z","words":"older ask in the nested app folder","chat":"Nested"},
{"roots":[%q],"asked_at":"2026-03-04T11:00:00Z","words":"newer ask in the parent project","chat":"Parent"}]}`, nested, parent))
	f := FollowUpFor(homePath, nested, "what about now?", briefTestNow)
	if len(f.Asks) != 2 || f.Asks[0].Words != "newer ask in the parent project" {
		t.Fatalf("the newest ask whose folder holds this one comes first: %+v", f.Asks)
	}
}

func TestFollowUpLeavesOldAsksAndFutureStampsOut(t *testing.T) {
	homePath, repo := t.TempDir(), t.TempDir()
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[
{"roots":[%q],"asked_at":"2026-02-01T10:00:00Z","words":"a month old ask","chat":"Old"},
{"roots":[%q],"asked_at":"2026-03-09T10:00:00Z","words":"a stamp from the future","chat":"Future"}]}`, repo, repo))
	out := FollowUpFor(homePath, repo, "what about now?", briefTestNow).Render()
	if strings.Contains(out, "month old") || strings.Contains(out, "future") || !strings.Contains(out, followUpQuestionSentence) {
		t.Fatalf("asks outside the window must not be served, and the agent must ask one question:\n%s", out)
	}
}

func TestFollowUpSaysWhenTheAskRecordIsMissingOrStale(t *testing.T) {
	repo := t.TempDir()
	missing := FollowUpFor(t.TempDir(), repo, "what about now?", briefTestNow).Render()
	if !strings.Contains(missing, "is missing, so this is not proof that no ask exists") || !strings.Contains(missing, followUpQuestionSentence) {
		t.Fatalf("a missing record must be named and must not read as 'no ask here':\n%s", missing)
	}
	homePath := t.TempDir()
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-03T12:00:00Z","asks":[{"roots":[%q],"asked_at":"2026-03-03T11:00:00Z","words":"ship it","chat":"Ship"}]}`, repo))
	stale := FollowUpFor(homePath, repo, "what about now?", briefTestNow).Render()
	if !strings.Contains(stale, "ship it") || !strings.Contains(stale, "24 hours old") {
		t.Fatalf("an old record still serves its ask and says how old it is:\n%s", stale)
	}
}

func TestFollowUpAsksWhichOneWhenTwoAsksHereAreMinutesApart(t *testing.T) {
	homePath, repo := t.TempDir(), t.TempDir()
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[
{"roots":[%q],"asked_at":"2026-03-04T11:40:00Z","words":"switch off the page tool on the helper seats","chat":"Seats"},
{"roots":[%q],"asked_at":"2026-03-04T11:20:00Z","words":"finish the five red lines","chat":"Red lines"}]}`, repo, repo))
	out := FollowUpFor(homePath, repo, "what about now?", briefTestNow).Render()
	if !strings.Contains(out, "ask the user one short question naming ask 1 and ask 2") || !strings.Contains(out, "2. Also asked here") || !strings.Contains(out, "finish the five red lines") {
		t.Fatalf("two asks minutes apart must lead to one narrow question naming both:\n%s", out)
	}
}

func TestFollowUpBriefLinesStayWithinTheLineClip(t *testing.T) {
	homePath, repo := t.TempDir(), t.TempDir()
	long := strings.Repeat("very long words ", 80)
	writeRecentAsksJSON(t, homePath, fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[{"roots":[%q],"asked_at":"2026-03-04T11:00:00Z","words":%q,"first_words":%q,"chat":%q,"chat_ref":%q,"owner":%q,"state":%q,"outcome":%q}]}`, repo, long, long, long, long, long, long, long))
	lines := followUpBriefLines(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: repo, Task: "what about now?"}, Now: briefTestNow})
	if len(lines) < 4 {
		t.Fatalf("expected the follow-up section, got %q", lines)
	}
	for _, line := range lines {
		if len(line) > orientBriefLineMaxBytes {
			t.Fatalf("line of %d bytes passes the brief's line clip: %.80q", len(line), line)
		}
	}
	if text := FollowUpFor(homePath, repo, "what about now?", briefTestNow).Render(); len(text) > FollowUpMaxBytes {
		t.Fatalf("follow-up text is %d bytes, cap %d", len(text), FollowUpMaxBytes)
	}
}

func TestFollowUpAtTheSizeCapKeepsTheFirstAsksOwnerStateAndOutcome(t *testing.T) {
	homePath, repo := t.TempDir(), t.TempDir()
	long := strings.Repeat("many words ", 60)
	var asks []string
	for i, at := range []string{"2026-03-04T11:40:00Z", "2026-03-04T11:20:00Z", "2026-03-04T09:00:00Z"} {
		asks = append(asks, fmt.Sprintf(`{"roots":[%q],"asked_at":%q,"words":%q,"first_words":%q,"chat":"chat %d %s","chat_ref":%q,"owner":%q,"state":"stopped on a usage limit","outcome":"OUTCOME-%d %s"}`, repo, at, fmt.Sprintf("ASK-%d %s", i+1, long), long, i+1, long, long, long, i+1, long))
	}
	writeRecentAsksJSON(t, homePath, `{"generated_at":"2026-03-04T11:59:00Z","asks":[`+strings.Join(asks, ",")+`]}`)
	out := FollowUpFor(homePath, repo, "what about now?", briefTestNow).Render()
	for _, want := range []string{"ASK-1", "Latest owner:", "State: chat stopped on a usage limit", "OUTCOME-1", "2. Also asked here"} {
		if !strings.Contains(out, want) {
			t.Fatalf("at the size cap the first ask keeps its owner, state and outcome, and ask 2 is named (missing %q):\n%s", want, out)
		}
	}
	if strings.Contains(out, "3. Also asked here") && !strings.Contains(out, "2. Also asked here") {
		t.Fatalf("numbering must not skip:\n%s", out)
	}
	if len(out) > FollowUpMaxBytes {
		t.Fatalf("follow-up text is %d bytes, cap %d", len(out), FollowUpMaxBytes)
	}
}

func TestPromptCheckCLIServesTheFollowUpOnlyForTheFirstMessageOfANewChat(t *testing.T) {
	homePath, lantern, _, _ := followUpServingFixture(t)
	run := func(args ...string) (int, string) {
		var stdout, stderr strings.Builder
		code := RunMemoryPromptCheckCLI(homePath, args, strings.NewReader("what about now?"), &stdout, &stderr, briefTestNow)
		return code, stdout.String() + stderr.String()
	}
	code, out := run("--fresh", "--cwd", lantern)
	if code != 0 || !strings.Contains(out, "raise the lantern yearly price to 699") || strings.Contains(out, "harbor") {
		t.Fatalf("--fresh must serve this folder's ask (exit %d):\n%s", code, out)
	}
	if code, out := run("--cwd", lantern); code != 0 || out != "" {
		t.Fatalf("without --fresh a bare follow-up is a reply inside a chat and gets nothing (exit %d):\n%s", code, out)
	}
	if code, out := run("--fresh", "--json", "--cwd", lantern); code != 0 || !strings.Contains(out, `"follow_up"`) || !strings.Contains(out, `"asks"`) {
		t.Fatalf("--json must carry the follow-up record (exit %d):\n%s", code, out)
	}
	if code, out := run("--bogus"); code != 2 || !strings.Contains(out, "usage: compound memory prompt-check") {
		t.Fatalf("an unknown flag must print usage and exit 2 (exit %d):\n%s", code, out)
	}
}

func TestFollowUpTextsSayTheUserNotHeOrHim(t *testing.T) {
	pronoun := regexp.MustCompile(`(?i)\b(he|him|his)\b`)
	for _, file := range []string{"followup.go", "prompt_check_cli.go"} {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		tags := map[*ast.BasicLit]bool{}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if field, ok := n.(*ast.Field); ok && field.Tag != nil {
				tags[field.Tag] = true
			}
			return true
		})
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING || tags[lit] {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatalf("%s: %s: %v", file, lit.Value, err)
			}
			if pronoun.MatchString(text) {
				t.Errorf("%s: %s", file, lit.Value)
			}
			return true
		})
	}
}
