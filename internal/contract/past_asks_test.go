package contract

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPastAskCueRecognizesATaskThatPointsBackAtTheUsersWords(t *testing.T) {
	for _, task := range []string{
		"Find my actual request about the chats",
		"what did I ask about the lantern price?",
		"I asked for a german onboarding last week, is it done?",
		"did I say the harbor build should wait?",
		"geçen hafta ne istemiştim, bul",
		"Find my request about the harbor icon",
		"<system-reminder>ctx</system-reminder> what happened to my original idea for the paywall",
	} {
		if !PastAskCue(task) {
			t.Errorf("%q points back at the user's earlier words", task)
		}
	}
	for _, task := range []string{"", "fix the login bug", "what about now?", "ask the user for the price", "make closing a chat never lose a requirement", "write the request handler",
		`Implement the "My Orders" page with a status filter.`, "show my requests in the account screen", "add a field for my question bank", "the kedidedimler string is a test fixture"} {
		if PastAskCue(task) {
			t.Errorf("%q does not point back at the user's earlier words", task)
		}
	}
}

func TestSaidPassagesCutAtHeadingsAndKeepEachUnderTheCap(t *testing.T) {
	passages := saidPassages(pastAskTarget)
	var section2 string
	for _, p := range passages {
		if len(p) > pastAskPassageMax {
			t.Fatalf("passage of %d bytes passes the cap", len(p))
		}
		if strings.HasPrefix(p, "## 2.") {
			section2 = p
		}
	}
	if !strings.Contains(section2, "rebuild what I actually wanted") || !strings.Contains(section2, "closing a chat can never again") || strings.Contains(section2, "storage exhaustion") {
		t.Fatalf("section 2 must be one passage holding its own bullets only: %q", section2)
	}
	long := strings.Repeat("One sentence about the lantern build. ", 120) + strings.Repeat("ü", 900)
	for _, p := range saidPassages(long) {
		if len(p) > pastAskPassageMax || !utf8.ValidString(p) {
			t.Fatalf("a long message must be cut under the cap on a rune boundary: %d bytes", len(p))
		}
	}
}

func TestPastAskWordsQuoteTheHeadingAndTheBestLines(t *testing.T) {
	query := briefTokens("can a fresh agent recover what I asked about archived conversations and what I actually wanted")
	var section string
	for _, p := range saidPassages(pastAskTarget) {
		if strings.HasPrefix(p, "## 2.") {
			section = p
		}
	}
	got := pastAskWords(section, query, nil)
	if !strings.HasPrefix(got, "2. Rebuild every intention I ever gave an agent … ") || !strings.Contains(got, "Read every archived conversation and rebuild what I actually wanted.") {
		t.Fatalf("the quote must carry the heading and the best matching line: %q", got)
	}
	if len(got) > pastAskWordsMax {
		t.Fatalf("quote of %d bytes passes %d", len(got), pastAskWordsMax)
	}
	row := `He asked that closing a chat never loses a requirement: "Make conversational intent durable enough that closing a chat can never again cause a requirement to disappear"`
	if got := pastAskWords(section, query, []string{row}); !strings.Contains(got, "closing a chat can never again cause a requirement to disappear") {
		t.Fatalf("the line a tracking row quotes is the line to show: %q", got)
	}
}

func TestPastAsksRenderStaysUnderItsCapAndKeepsTheFirstAsksRow(t *testing.T) {
	long := strings.Repeat("many words here ", 60)
	var asks []PastAsk
	for i := 0; i < pastAsksMax; i++ {
		asks = append(asks, PastAsk{
			SaidMessage: SaidMessage{Chat: long, ChatRef: long, MessageRef: fmt.Sprintf("msg-%d", i), Owner: long, Reply: long, ReplyAt: "2026-03-04T11:00:00Z",
				Rows: []SaidRow{{Key: fmt.Sprintf("ROW-%d", i+1), State: long, Next: long, Role: "Ops"}, {Key: "R2", Next: long}, {Key: "R3"}}},
			At: briefTestNow, Words: clip(long, pastAskWordsMax),
		})
	}
	out := PastAsks{Searched: 9, Asks: asks}.Render()
	if len(out) > PastAsksMaxBytes {
		t.Fatalf("render is %d bytes, cap %d", len(out), PastAsksMaxBytes)
	}
	for _, want := range []string{"1. Asked", "Tracked as ROW-1 (Ops)", "Also tracked as 1 more row(s)", "Owner:", "ask the user one short question"} {
		if !strings.Contains(out, want) {
			t.Fatalf("at the cap the first ask keeps its row and owner (missing %q):\n%s", want, out)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "   - Tracked as") && len(line) > orientBriefLineMaxBytes {
			t.Fatalf("row line of %d bytes passes the brief's line clip", len(line))
		}
	}
	full := PastAsks{Searched: 3}
	for i := 0; i < pastAsksMax; i++ {
		full.Asks = append(full.Asks, PastAsk{SaidMessage: SaidMessage{Chat: "c", ChatRef: "r", Owner: "o", Reply: fmt.Sprintf("REPLY-%d %s", i+1, strings.Repeat("x", 170))}, At: briefTestNow, Words: strings.Repeat("w", 570)})
	}
	if out := full.Render(); !strings.Contains(out, "REPLY-1") || len(out) > PastAsksMaxBytes || strings.Contains(out, "3. Asked") {
		t.Fatalf("at the cap the first ask keeps its reply before more asks are kept (%d bytes):\n%s", len(out), out)
	}
	owned := pastAskOwner(PastAsk{SaidMessage: SaidMessage{Chat: "c"}, Work: []FollowUpWork{{ID: "work_a", State: "ready", Owner: "release-team"}, {ID: "work_b", State: "running", Holder: "seat-2", Owner: "release-team"}, {ID: "work_c", Missing: true}}})
	for _, want := range []string{"work work_a is ready, owned by release-team", "work work_b is running, held by seat-2", "work_c (no such work record here)"} {
		if !strings.Contains(owned, want) {
			t.Fatalf("the owner line must name each work's owner or holder (missing %q): %s", want, owned)
		}
	}
	if none := (PastAsks{Searched: 9}).Render(); !strings.Contains(none, "9 searched") {
		t.Fatalf("no match must say how many messages were searched: %q", none)
	}
	if empty := (PastAsks{}).Render(); empty != "" {
		t.Fatalf("nothing searched must print nothing: %q", empty)
	}
}

func TestPastAskBriefLinesStayWithinTheLineClip(t *testing.T) {
	homePath, repo := pastAskFixture(t, true)
	lines := pastAskBriefLines(OrientBriefInput{HomePath: homePath, Input: Input{Cwd: repo, Task: pastAskTask}, Now: briefTestNow})
	if len(lines) < 4 {
		t.Fatalf("expected the earlier-asks block, got %q", lines)
	}
	for _, line := range lines {
		if len(line) > orientBriefLineMaxBytes {
			t.Fatalf("line of %d bytes passes the brief's line clip: %.80q", len(line), line)
		}
	}
	asks, ok := PastAsksFor(homePath, pastAskTask, briefTestNow)
	if !ok || len(asks.Asks) == 0 || asks.Searched != 7 {
		t.Fatalf("the seven messages inside the window are searched and some match: ok=%v searched=%d asks=%d", ok, asks.Searched, len(asks.Asks))
	}
}
