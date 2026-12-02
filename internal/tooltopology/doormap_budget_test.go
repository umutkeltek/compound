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

func TestOperatorModelWithinRoomKeepsEveryHeadingAndNamesRulesLeftOut(t *testing.T) {
	section := func(heading string, n int) string {
		return "## " + heading + "\n" + strings.Repeat("- a rule line of about forty bytes here\n", n)
	}
	model := section("First", 40) + section("Second", 40) + section("Who", 40) + section("Third", 40)
	whole := renderOperatorModelWithin(model, 0, 0)
	if !strings.Contains(whole, "## Third") || strings.Contains(whole, "## Who") {
		t.Fatalf("without a room every rule section is served and background past the budget is left out")
	}
	for _, room := range []int{2500, 900} {
		out := renderOperatorModelWithin(model, 0, room)
		if len(out) > room || !strings.Contains(out, "## First\n- a rule line of about forty bytes here\n") {
			t.Fatalf("room %d: the first rules are served whole:\n%s", room, out)
		}
		for _, heading := range []string{"## Second", "## Who", "## Third"} {
			if !strings.Contains(out, heading) {
				t.Fatalf("room %d: heading %q lost:\n%s", room, heading, out)
			}
		}
		if !strings.Contains(out, "Not served here, for lack of room: rules ") || !strings.Contains(out, "4.1-4.40. ") {
			t.Fatalf("room %d: rules left out are named from the end of the file:\n%s", room, out)
		}
	}
}

func TestCompactDoorMapKeepsProofIdentityOrOmitsProof(t *testing.T) {
	at := doorNow.Truncate(time.Second)
	d := Door{Name: "browser-signed-in", Status: StatusPass, Version: "2.0", ProofVersion: "1.0",
		LastProofAt: at.Format(time.RFC3339Nano), ProofSource: "receipt:browser", Use: strings.Repeat("run ", 30)}
	for room := 40; room <= 110; room++ {
		pass := strings.Join(shortPassLines([]Door{d}, room), "\n")
		if len(pass) > room || (strings.Contains(pass, "proof") && !strings.Contains(pass, "on 1.0")) {
			t.Errorf("at %d bytes compact pass printed a partial identity: %q", room, pass)
		}
	}
	d.Status = StatusFail
	d.Version = strings.Repeat("version-", 6)
	d.Detail = strings.Repeat("failure ", 20)
	for room := 96; room <= 170; room++ {
		fail := strings.Join(fitBadLines([]Door{d}, room), "\n")
		if len(fail) > room || (strings.Contains(fail, "proof") && !strings.Contains(fail, "on 1.0")) {
			t.Errorf("at %d bytes compact failure printed a partial identity: %q", room, fail)
		}
	}
}
