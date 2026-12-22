package contract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecentOperatorWordsRecallBeforeAgentNotes(t *testing.T) {
	home, notes := meaningTestHome(t, "")
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	ledger := filepath.Join(home, RecentOperatorWordsRelPath)
	if err := os.MkdirAll(filepath.Dir(ledger), 0o700); err != nil {
		t.Fatal(err)
	}
	rows := `{"id":"credits","v":1,"date":"2026-12-21","source":{"time":"2026-12-21T01:28"},"words":"And open air credits are given monthly, not daily, every month. And it may need to be claimed, and you are responsible for that.","class":"constraint"}
{"id":"offers","v":1,"date":"2026-12-21","source":{"time":"2026-12-21T13:13"},"words":"Enable both offers in Türkiye at the existing Apple prices","class":"need"}
{"id":"copy","v":1,"date":"2026-12-20","words":"ENABLE BOTH OFFERS IN TÜRKİYE AT THE EXISTING APPLE PRICES","class":"need"}
{"id":"expired","v":1,"date":"2026-12-19","source":{"time":"2026-12-18T23:59:59Z"},"words":"expired statement","class":"correction"}
{"id":"withdrawn","v":1,"date":"2026-12-21","words":"withdrawn statement","class":"correction"}
{"id":"withdrawn","v":2,"retracted":true}
{"id":"broken"
`
	if err := os.WriteFile(ledger, []byte(rows), 0o600); err != nil {
		t.Fatal(err)
	}
	writeNote(t, notes, "agent-advice.md", "agent advice", "OpenAI key and app price in Turkey", "Fixture note by an agent.")
	for _, tc := range []struct{ task, want string }{
		{"the note-validity nightly job failed because the OpenAI key was refused; fix it", "open air credits are given monthly"},
		{"what price should the new app have in Turkey", "Enable both offers in Türkiye at the existing Apple prices"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			brief := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: Input{Task: tc.task}, Pack: briefTestPack(), Now: now})
			match, note := strings.Index(brief, tc.want), strings.Index(brief, "agent-advice.md")
			if match < 0 || note < match || len(brief) > OrientBriefMaxBytes {
				t.Fatalf("operator words must precede the agent note in the capped brief:\n%s", brief)
			}
			prompt := PromptRecallWith(home, tc.task, PromptRecallOptions{Now: now}).Render()
			if !strings.Contains(prompt, tc.want) || len(prompt) > PromptRecallMaxBytes {
				t.Fatalf("prompt check missed live operator words:\n%s", prompt)
			}
		})
	}
	start := RecentOperatorWords(home, now, RecentOperatorWordsBudget)
	credits, offers := strings.Index(start, "open air credits"), strings.Index(start, "Enable both offers")
	if credits < 0 || offers < credits || strings.Count(strings.ToLower(start), "enable both offers") != 1 ||
		strings.Contains(start, "expired") || strings.Contains(start, "withdrawn") || len(start) > RecentOperatorWordsBudget {
		t.Fatalf("session words must be in range, unique and prioritize constraints:\n%s", start)
	}
	if missing := RecentOperatorWords(t.TempDir(), now, RecentOperatorWordsBudget); missing != "" {
		t.Fatalf("missing ledger produced %q", missing)
	}
}

func TestRecentOperatorWordsUseSourceClockAndWholeDate(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 22, 0, 5, 0, 0, time.FixedZone("UTC+3", 3*3600))
	ledger := filepath.Join(home, RecentOperatorWordsRelPath)
	if err := os.MkdirAll(filepath.Dir(ledger), 0o700); err != nil {
		t.Fatal(err)
	}
	rows := `{"id":"local","date":"2026-12-22","source":{"time":"2026-12-22T00:04"},"words":"Local correction","class":"correction"}
{"id":"utc","date":"2026-12-22","source":{"time":"2026-12-21T21:03","harness":"his-words"},"words":"Recorded decision","class":"decision"}
{"id":"date-only","date":"2026-12-19","words":"Date only decision","class":"decision"}
{"id":"out-of-range","date":"2026-12-18","words":"expired date-only statement","class":"decision"}
`
	for i := range 3 {
		rows += fmt.Sprintf(`{"id":"permission%d","date":"2026-12-22","source":{"time":"2026-12-22T00:05"},"words":%q,"class":"permission"}`+"\n", i, fmt.Sprintf("Permission %d: %s", i, strings.Repeat("more detail ", 40)))
	}
	if err := os.WriteFile(ledger, []byte(rows), 0o600); err != nil {
		t.Fatal(err)
	}
	got := RecentOperatorWords(home, now, 160)
	local, utc, dateOnly := strings.Index(got, "Local correction"), strings.Index(got, "Recorded decision"), strings.Index(got, "Date only decision")
	if local < 0 || utc < local || dateOnly < utc || strings.Contains(got, "expired") || strings.Contains(got, "Permission") {
		t.Fatalf("newest corrections and decisions must fit before permissions:\n%s", got)
	}
}
