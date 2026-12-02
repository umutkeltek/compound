package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRecentAsksJSON(t *testing.T, homePath, body string) {
	t.Helper()
	path := filepath.Join(homePath, "state", "recent-asks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func followUpServingFixture(t *testing.T) (homePath, lantern, harbor, unrelated string) {
	t.Helper()
	root := t.TempDir()
	homePath = filepath.Join(root, "home")
	lantern = filepath.Join(root, "products", "lantern")
	harbor = filepath.Join(root, "products", "harbor")
	unrelated = filepath.Join(root, "products", "lantern-site")
	for _, dir := range []string{homePath, lantern, harbor, unrelated} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeRecentAsksJSON(t, homePath, `{
  "schema_version": "compound.recent_asks.v0.1",
  "generated_at": "2026-03-04T11:50:00Z",
  "asks": [
    {"roots": ["`+lantern+`"], "asked_at": "2026-03-03T09:00:00Z", "words": "translate the lantern onboarding into german", "chat": "Lantern German onboarding", "chat_ref": "chat-lantern-old", "owner": "chat Lantern German onboarding", "state": "finished", "outcome": "German onboarding shipped in build 41"},
    {"roots": ["`+lantern+`"], "asked_at": "2026-03-04T10:00:00Z", "words": "raise the lantern yearly price to 699 and rewrite the paywall text", "first_words": "rebuild the lantern paywall for revenue", "chat": "Lantern paywall and price", "chat_ref": "chat-lantern-new", "owner": "chat Lantern paywall and price (opus)", "state": "ended on a question to him", "outcome": "Paywall text drafted; price change waits for the pricing record", "outcome_at": "2026-03-04T10:40:00Z"},
    {"roots": ["`+harbor+`"], "asked_at": "2026-03-04T11:30:00Z", "words": "fix the harbor sync crash on launch", "chat": "Harbor sync crash", "chat_ref": "chat-harbor", "owner": "chat Harbor sync crash", "state": "running", "outcome": "crash reproduced on build 12"}
  ]
}`)
	return homePath, lantern, harbor, unrelated
}

func TestOrientBriefRecoversTheLastAskOfThisFolderForABareFollowUp(t *testing.T) {
	homePath, lantern, _, _ := followUpServingFixture(t)
	out := RenderOrientBrief(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: filepath.Join(lantern), Task: "what about now?", RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
	for _, want := range []string{
		"raise the lantern yearly price to 699 and rewrite the paywall text",
		"Lantern paywall and price (opus)",
		"ended on a question to him",
		"Paywall text drafted; price change waits for the pricing record",
		"chat-lantern-new",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("a bare follow-up must recover the ask, owner, state and outcome of this folder (missing %q):\n%s", want, out)
		}
	}
	if strings.Contains(out, "harbor") {
		t.Fatalf("an ask from another folder must never be served here:\n%s", out)
	}
	if i, j := strings.Index(out, "raise the lantern yearly price"), strings.Index(out, "translate the lantern onboarding"); j >= 0 && j < i {
		t.Fatalf("the latest ask of the folder must come first:\n%s", out)
	}
}

func TestOrientBriefAsksOneQuestionForABareFollowUpInAnUnrelatedFolder(t *testing.T) {
	homePath, _, _, unrelated := followUpServingFixture(t)
	out := RenderOrientBrief(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: unrelated, Task: "what about now?", RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
	if strings.Contains(out, "lantern yearly price") || strings.Contains(out, "harbor sync") || strings.Contains(out, "German onboarding") {
		t.Fatalf("an unrelated folder must not get the nearest ask as a guess:\n%s", out)
	}
	if strings.Count(out, "one short question") != 1 {
		t.Fatalf("an unrelated folder must get exactly one narrow question back:\n%s", out)
	}
}

func TestOrientBriefForAnOrdinaryTaskIsUnchangedByTheAskRecord(t *testing.T) {
	homePath, lantern, _, _ := followUpServingFixture(t)
	bare := t.TempDir()
	for _, task := range []string{"fix the lantern paywall layout on small phones", "review the release notes for build 42", "continue the german translation of the store listing"} {
		with := RenderOrientBrief(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: lantern, Task: task, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
		without := RenderOrientBrief(OrientBriefInput{HomePath: bare, Input: Input{Cwd: lantern, Task: task, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
		if with != without {
			t.Fatalf("an ordinary task must get the same brief with or without the ask record (%q):\nwith:\n%s\nwithout:\n%s", task, with, without)
		}
	}
}

func TestOrientBriefForAFollowUpIsSilentWhenTheAskRecordFileDoesNotExist(t *testing.T) {
	homePath, repo := t.TempDir(), t.TempDir()
	in := func(task string) OrientBriefInput {
		return OrientBriefInput{HomePath: homePath, Input: Input{Cwd: repo, Task: task, RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow}
	}
	ordinary := RenderOrientBrief(in("tidy the project notes"))
	for _, task := range []string{"where were we", "what about now?"} {
		got := RenderOrientBrief(in(task))
		block := FollowUpFor(homePath, repo, task, briefTestNow).Render()
		if !strings.Contains(block, "is missing, so this is not proof that no ask exists") {
			t.Fatalf("prompt-check must still report the missing record for %q:\n%s", task, block)
		}
		if withoutBlock := strings.TrimPrefix(got, block+"\n\n"); got != withoutBlock {
			t.Fatalf("the brief for %q must be the brief with the follow-up lines removed:\n%s", task, got)
		}
		for _, word := range []string{"names no task", "recent-asks", "recent asks", "one short question"} {
			if strings.Contains(got, word) {
				t.Fatalf("the brief for %q carries %q without an ask record:\n%s", task, word, got)
			}
		}
		if got != ordinary {
			t.Fatalf("the brief for %q must be byte-identical to an ordinary task's brief in this home:\ngot:\n%s\nordinary:\n%s", task, got, ordinary)
		}
	}
}

func TestOrientBriefForAFollowUpStillShowsTheBlockWhenTheAskRecordExists(t *testing.T) {
	repo := t.TempDir()
	cases := []struct{ name, record, want string }{
		{"unreadable", `{not json`, "is unreadable"},
		{"stale", fmt.Sprintf(`{"generated_at":"2026-03-03T12:00:00Z","asks":[{"roots":[%q],"asked_at":"2026-03-03T11:00:00Z","words":"ship it","chat":"Ship"}]}`, repo), "24 hours old"},
		{"no ask here", `{"generated_at":"2026-03-04T11:59:00Z","asks":[]}`, "one short question"},
		{"asks found", fmt.Sprintf(`{"generated_at":"2026-03-04T11:59:00Z","asks":[{"roots":[%q],"asked_at":"2026-03-04T11:00:00Z","words":"set the lantern price","chat":"Lantern price"}]}`, repo), "set the lantern price"},
	}
	for _, c := range cases {
		homePath := t.TempDir()
		writeRecentAsksJSON(t, homePath, c.record)
		out := RenderOrientBrief(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: repo, Task: "where were we", RepoKind: "product"}, Pack: briefTestPack(), Now: briefTestNow})
		if !strings.Contains(out, "names no task") || !strings.Contains(out, c.want) || (c.name != "unreadable" && strings.Contains(out, "unreadable")) {
			t.Fatalf("%s: a present record must still give the follow-up block with %q:\n%s", c.name, c.want, out)
		}
	}
}
