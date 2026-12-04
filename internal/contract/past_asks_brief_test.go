package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

const pastAskTarget = `# Operation: run everything while I am away

I leave on March 20 for three months. Treat my absence as a forcing function to remove me as the bottleneck of every project. Do not optimize for what a small team could do. Investigate, benchmark, implement, validate and document, and coordinate the execution wherever possible.

## 1. Make the five machines act as one

- Route builds, tests and simulations to the machine with the most idle room.
- Find every storage, memory and network bottleneck and turn each into a benchmark.

## 2. Rebuild every intention I ever gave an agent

- Read every archived conversation and rebuild what I actually wanted.
- Extract explicit requests, hidden requirements, open questions and abandoned promises.
- Find everything marked complete that is not complete.
- Make conversational intent durable enough that closing a chat can never again cause a requirement to disappear.

No conversation should need my attention because I forgot what happened inside it.

## 3. Make storage exhaustion extinct

- Watch every disk, move cold data to the archive before it fills, and prove the restore works.`

type pastAskFixtureMsg struct {
	At         string   `json:"at"`
	Chat       string   `json:"chat"`
	ChatRef    string   `json:"chat_ref"`
	MessageRef string   `json:"message_ref"`
	Text       string   `json:"text"`
	Owner      string   `json:"owner,omitempty"`
	Reply      string   `json:"reply,omitempty"`
	ReplyAt    string   `json:"reply_at,omitempty"`
	WorkIDs    []string `json:"work_ids,omitempty"`
	Rows       []any    `json:"rows,omitempty"`
}

func pastAskFixture(t *testing.T, withSaid bool) (homePath, repo string) {
	t.Helper()
	root := t.TempDir()
	homePath, repo = filepath.Join(root, "home"), filepath.Join(root, "repo")
	writePastAskRecord(t, homePath, repo, withSaid)
	return homePath, repo
}

func writePastAskRecord(t *testing.T, homePath, repo string, withSaid bool) string {
	t.Helper()
	for _, dir := range []string{homePath, repo} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	store, err := work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Create(work.CreateInput{Owner: "release-team", Actor: "release-team", SuccessPredicate: "closing a chat never loses a requirement", State: "ready"}, briefTestNow.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	pasted := "fix the existing recall job first, then check one real handoff from a fresh chat: it should find the right work and resume without the agent asking me to repeat myself"
	said := []pastAskFixtureMsg{
		{At: "2026-03-04T09:10:00Z", Chat: "Lantern price", ChatRef: "chat-lantern", MessageRef: "msg-lantern", Text: "raise the lantern yearly price to 699 and rewrite the paywall text", Reply: "Price change waits for the pricing record."},
		{At: "2026-03-03T14:32:00Z", Chat: "Lesson recording", ChatRef: "chat-lesson", MessageRef: "msg-short", Text: "So will this problem happen again? or is it already fixed?"},
		{At: "2026-03-03T17:29:00Z", Chat: "Architecture from semantics", ChatRef: "chat-arch-1", MessageRef: "msg-paste-1", Text: "is someone on this? " + pasted},
		{At: "2026-03-03T17:32:00Z", Chat: "Architecture from first principles", ChatRef: "chat-arch-2", MessageRef: "msg-paste-2", Text: "what is the handoff prompt? " + pasted},
		{At: "2026-03-03T08:00:00Z", Chat: "Harbor sync crash", ChatRef: "chat-harbor", MessageRef: "msg-harbor", Text: "fix the harbor sync crash on launch and add a test that reproduces it"},
		{At: "2026-03-02T16:00:00Z", Chat: "German onboarding", ChatRef: "chat-german", MessageRef: "msg-german", Text: "translate the lantern onboarding into german and check the screenshots"},
		{At: "2026-03-02T11:44:00Z", Chat: "Run the studio while I am away", ChatRef: "chat-away", MessageRef: "msg-away-1", Text: pastAskTarget,
			Owner: "chat 'Run the studio while I am away' (fixture-model)", Reply: "Line 4 is done: the second machine restarted.", ReplyAt: "2026-03-02T12:30:00Z", WorkIDs: []string{w.ID},
			Rows: []any{map[string]string{"key": "M-1", "what": "He asked that builds go to the idle machine: \"Route builds, tests and simulations to the machine with the most idle room\"", "state": "done", "role": "Ops"},
				map[string]string{"key": "S-1", "what": "He asked to \"move cold data to the archive before it fills\"", "state": "ready", "role": "Ops"},
				map[string]string{"key": "I-7", "what": "He asked that closing a chat never loses a requirement: \"Make conversational intent durable enough that closing a chat can never again cause a requirement to disappear\"", "state": "ready", "next": "Make the normal brief pass the fresh-agent test by reusing the ask ledger", "role": "Ops"}}},
		{At: "2026-02-01T10:00:00Z", Chat: "Old recall chat", ChatRef: "chat-old", MessageRef: "msg-old", Text: "OLD-ASK: a fresh agent must recover my actual request about chat recall and what happened, never make me explain it again"},
	}
	record := map[string]any{
		"schema_version": "compound.recent_asks.v0.1",
		"generated_at":   "2026-03-04T11:50:00Z",
		"asks": []map[string]any{
			{"roots": []string{repo}, "asked_at": "2026-03-04T09:10:00Z", "words": "raise the lantern yearly price to 699 and rewrite the paywall text", "chat": "Lantern price", "chat_ref": "chat-lantern"},
			{"roots": []string{repo}, "asked_at": "2026-03-03T19:00:00Z", "words": "card flows: press every button on the site", "first_words": "Operation: run everything while I am away", "chat": "Run the studio while I am away", "chat_ref": "chat-away", "outcome": "Every card flow is pressed by a machine."},
		},
	}
	if withSaid {
		record["said"] = said
	}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	writeRecentAsksJSON(t, homePath, string(body))
	return w.ID
}

const pastAskTask = "Before my trip, can a fresh agent recover what I asked about the archived chats and not make me explain it again? Find my actual request, who handles chat recall, and what happened."

func TestOrientBriefServesTheEarlierAskATaskPointsBackTo(t *testing.T) {
	root := t.TempDir()
	homePath, repo := filepath.Join(root, "home"), filepath.Join(root, "repo")
	workID := writePastAskRecord(t, homePath, repo, true)
	out := RenderOrientBrief(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: repo, Task: pastAskTask, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
	for _, want := range []string{
		"Rebuild every intention I ever gave an agent",
		"closing a chat can never again cause a requirement to disappear",
		"Run the studio while I am away",
		"msg-away-1",
		"Tracked as I-7 (Ops), state: ready",
		"Make the normal brief pass the fresh-agent test",
		"(fixture-model)",
		"work " + workID + " is ready",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("a task that points back at an earlier ask must be served the user's words, the row, its owner and outcome (missing %q):\n%s", want, out)
		}
	}
	if strings.Contains(out, "will this problem happen again") {
		t.Fatalf("a short message sharing two common words with the task must not be served as the ask:\n%s", out)
	}
	if strings.Contains(out, "OLD-ASK") {
		t.Fatalf("a message older than the window must not be served:\n%s", out)
	}
	if n := strings.Count(out, "resume without the agent asking me"); n > 1 {
		t.Fatalf("the same text pasted into two chats must be served once, got %d:\n%s", n, out)
	}
	if i, j := strings.Index(out, "Tracked as I-7"), strings.Index(out, "Tracked as M-1"); j >= 0 && j < i {
		t.Fatalf("the row about the chosen section must come before the message's other rows:\n%s", out)
	}
	if strings.Contains(out, "second machine restarted") {
		t.Fatalf("an ask its rows track must not be given the chat's next reply as its outcome:\n%s", out)
	}
	if strings.Contains(out, "card flows: press every button") {
		t.Fatalf("the later ask of the same chat must not stand in for the earlier one:\n%s", out)
	}
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("brief is %d bytes, cap %d", len(out), OrientBriefMaxBytes)
	}
}

func TestOrientBriefForATaskThatDoesNotPointBackIsUnchangedByTheMessages(t *testing.T) {
	withHome, repo := pastAskFixture(t, true)
	withoutHome := filepath.Join(t.TempDir(), "home")
	_ = writePastAskRecord(t, withoutHome, repo, false)
	for _, task := range []string{
		"fix the lantern paywall layout on small phones",
		"make closing a chat never lose a requirement",
		"what about now?",
	} {
		with := RenderOrientBrief(OrientBriefInput{HomePath: withHome, Input: Input{Cwd: repo, Task: task, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
		without := RenderOrientBrief(OrientBriefInput{HomePath: withoutHome, Input: Input{Cwd: repo, Task: task, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
		if with != without {
			t.Fatalf("a task that does not point back at the user's words gets the same brief with or without the messages (%q):\nwith:\n%s\nwithout:\n%s", task, with, without)
		}
	}
}

func TestOrientBriefStaysSilentWhenTheRecordHasNoMessages(t *testing.T) {
	homePath, repo := pastAskFixture(t, false)
	bare := t.TempDir()
	with := RenderOrientBrief(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: repo, Task: pastAskTask, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
	without := RenderOrientBrief(OrientBriefInput{HomePath: bare, Input: Input{Cwd: repo, Task: pastAskTask, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
	if with != without {
		t.Fatalf("a record from a writer that keeps no messages must not change the brief:\nwith:\n%s\nwithout:\n%s", with, without)
	}
}
