package hook

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/mem"
)

const revcOldSaveLine = "When a piece of work ends or the user stops, save a handoff for the next session: `compound handoff write --decided \"<what was decided>\" --open \"<what is left>\"`."

func TestRevC_KeepPartDropsTheOldSaveLineWhereItUsedToFit(t *testing.T) {
	keep := keepForNextTimeLine("compound", "claude_code")
	text := strings.Repeat("t", SessionStartMaxBytes-len(revcOldSaveLine)-2-50)
	base := appendHandoffParts(text, SessionStartMaxBytes, "", revcOldSaveLine)
	got := appendHandoffParts(text, SessionStartMaxBytes, "", keepForNextTimeParts(Fixture{Harness: "claude_code"}, t.TempDir(), "compound")...)
	t.Logf("old save line %d B, keep part %d B, room left %d B", len(revcOldSaveLine), len(keep), SessionStartMaxBytes-len(text))
	if strings.HasSuffix(base, revcOldSaveLine) && got == text {
		t.Errorf("PROVEN (unit): the base text ended with the handoff save line; the branch text has no save instruction at all")
	}
}

func TestRevC_RealSessionStartLosesTheSaveLineInTheWindow(t *testing.T) {
	keep := keepForNextTimeLine("compound", "claude_code")
	hits := 0
	for n := 7000; n <= 9000; n += 40 {
		home := t.TempDir()
		var b strings.Builder
		b.WriteString("## Standing rules\n")
		for b.Len() < n {
			fmt.Fprintf(&b, "- Rule %d: a plain sentence the user wrote for every agent, about eighty bytes long.\n", b.Len())
		}
		writeHookOperatorModel(t, home, b.String())
		out := liveStartFor(t, home, t.TempDir())
		room := SessionStartMaxBytes - len(out)
		if !strings.Contains(out, "Keep for next time") && !strings.Contains(out, "handoff write") && room >= len(revcOldSaveLine)+2 {
			hits++
			if hits == 1 {
				t.Errorf("PROVEN (live): rules file %d B -> session start %d B, %d B of room left; the base would have added the %d-B save line, the branch adds nothing (keep part is %d B)", n, len(out), room, len(revcOldSaveLine), len(keep))
			}
		}
	}
	t.Logf("rules-file sizes in the window: %d of 51 tried", hits)
}

func TestRevC_StarterLessonsOutrankAUsersAnyToolLesson(t *testing.T) {
	starters, err := StarterLessons()
	if err != nil {
		t.Fatal(err)
	}
	user := Lesson{ID: "claim_aaaaaaaaaaaa", Tools: []string{"*"}, Pattern: `git\s+add\s`, Apply: "MY OWN LESSON", Source: "lesson:claim_aaaaaaaaaaaa"}
	entries := []rankedLesson{{lesson: user, seq: 7}}
	for _, s := range starters {
		entries = append(entries, rankedLesson{lesson: s})
	}
	ranked := rankLessons(entries)
	rank := 0
	for i, l := range ranked {
		if l.ID == user.ID {
			rank = i + 1
		}
	}
	matches := MatchLessons(ranked, "Bash", "git add -A .env")
	var ids []string
	for _, m := range matches {
		ids = append(ids, m.ID)
	}
	t.Logf("user lesson rank %d of %d; served for `git add -A .env`: %v", rank, len(ranked), ids)
	if rank == len(ranked) && !strings.Contains(strings.Join(ids, ","), user.ID) {
		t.Errorf("PROVEN: the user's own lesson ranks last behind 8 starters and is not served on `git add -A .env`")
	}
}

func TestRevC_StarterLessonCost(t *testing.T) {
	starters, err := StarterLessons()
	if err != nil {
		t.Fatal(err)
	}
	var total time.Duration
	for _, s := range starters {
		cost, err := mem.MeasureLessonPattern(s.Pattern, true, false)
		if err != nil {
			t.Fatal(err)
		}
		total += cost.Worst
		t.Logf("%-40s worst %-10s on %s (%d B), limit %s, slow=%v", s.ID, cost.Worst, cost.Subject, cost.Bytes, cost.Limit, cost.Slow())
		if cost.Slow() {
			t.Errorf("PROVEN: %s is over its cost limit", s.ID)
		}
	}
	t.Logf("sum of worst cases: %s", total)
	index, problems := BuildLessonIndex(starters, lessonTestNow)
	if len(problems) > 0 {
		t.Fatalf("starter index problems: %v", problems)
	}
	path := filepath.Join(t.TempDir(), "hook-lessons.json")
	if err := WriteLessonIndex(path, index); err != nil {
		t.Fatal(err)
	}
	subject := strings.Repeat("go test ./... | python3 x <<E git add -A git push -f rm -rf ", 16<<10/50)
	input, _ := json.Marshal(map[string]any{"command": subject[:16<<10]})
	start := time.Now()
	const runs = 50
	for i := 0; i < runs; i++ {
		MatchLessonsFile(path, "Bash", input)
	}
	t.Logf("8 starters, 16 KiB worst-shaped command: %s per call", time.Since(start)/runs)
}
