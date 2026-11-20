package tooltopology

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func budgetDoorMapHome(t *testing.T, now time.Time) string {
	t.Helper()
	home := t.TempDir()
	var doors []string
	for i := 0; i < 40; i++ {
		status := "PASS"
		if i < 6 {
			status = "FAIL"
		}
		doors = append(doors, fmt.Sprintf(`{"door":"door%02d","status":%q,"detail":"cause %02d %s","use":"tool%02d run %s"}`,
			i, status, i, strings.Repeat("d", 180), i, strings.Repeat("u", 180)))
	}
	if _, err := Refresh(home, Inputs{DoorsJSON: []byte("[" + strings.Join(doors, ",") + "]"), DoorsObservedAt: now.Add(-time.Hour)}, now); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestSessionDoorMapWithinKeepsFailingLinesFirst(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	d := LoadSessionDoorMap(budgetDoorMapHome(t, now), now, DefaultDoorMapTTL)
	full := d.Full()
	if text, complete := d.Within(len(full)); text != full || !complete {
		t.Fatalf("a budget the full map fits must serve it unchanged")
	}
	for _, budget := range []int{1800, 1200, d.Floor()} {
		text, complete := d.Within(budget)
		if len(text) > budget || !complete {
			t.Fatalf("budget %d: %d bytes, complete=%v", budget, len(text), complete)
		}
		for i := 0; i < 6; i++ {
			if !strings.Contains(text, fmt.Sprintf("FAIL door%02d: cause %02d", i, i)) {
				t.Fatalf("budget %d: failing door%02d lost:\n%s", budget, i, text)
			}
		}
		if !strings.HasSuffix(text, DoorMapShortenedLine) {
			t.Fatalf("budget %d: shortened map must end naming `compound doors show`:\n%s", budget, text)
		}
	}
	text, complete := d.Within(400)
	if len(text) > 400 || complete || !strings.Contains(text, "more failing or human-only doors: compound doors show") {
		t.Fatalf("a budget below the floor must count the doors it cannot show (complete=%v):\n%s", complete, text)
	}
}

func TestOperatorModelWithinRoomDropsFromTheEndAndCutsOnlyTheFirstRuleSection(t *testing.T) {
	section := func(heading string, n int) string {
		return "## " + heading + "\n" + strings.Repeat("- a rule line of about forty bytes here\n", n)
	}
	model := section("First", 40) + section("Second", 40) + section("Who", 40) + section("Third", 40)
	whole := renderOperatorModelWithin(model, 0, 0)
	if !strings.Contains(whole, "## Third") || strings.Contains(whole, "## Who") {
		t.Fatalf("without a room every rule section is served and background past the budget is left out")
	}
	out := renderOperatorModelWithin(model, 0, 2500)
	if len(out) > 2500 || !strings.Contains(out, "## Second") || strings.Contains(out, "## Third") ||
		!strings.Contains(out, `"Third" (`) || !strings.Contains(out, `"Who" (`) {
		t.Fatalf("room 2500: late rule sections go whole and are named:\n%s", out)
	}
	out = renderOperatorModelWithin(model, 0, 900)
	if len(out) > 900 || !strings.Contains(out, "## First\n- a rule line") || !strings.Contains(out, `"First" (cut after `) {
		t.Fatalf("room 900: the first rule section is served as far as whole lines fit:\n%s", out)
	}
}
