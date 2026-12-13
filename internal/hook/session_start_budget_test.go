package hook

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/tooltopology"
)

// budgetModel builds an operator model of rule sections shaped like a real
// one: ruleLines lines under the first heading, then the other rule sections,
// then one background section.
func budgetModel(ruleLines int) string {
	section := func(heading string, n int) string {
		var b strings.Builder
		b.WriteString("## " + heading + "\n")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "- Rule %d of %s: a plain sentence the operator wrote for every agent, about one hundred bytes.\n", i, heading)
		}
		return b.String()
	}
	return "# Operator model\n\n" +
		section("Standing constraints for agents", ruleLines) +
		section("What agents may do without asking", 6) +
		section("How to write to him", 6) +
		section("Autonomy", 8) +
		section("Standing decisions", 8) +
		section("Who", 10)
}

// fortyDoorHome seeds a door map of forty doors (six failing or human-only
// with long causes, the rest passing with long recipes), MCP sets and models.
func fortyDoorHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	var doors []string
	for i := 0; i < 40; i++ {
		status := "PASS"
		switch {
		case i < 4:
			status = "FAIL"
		case i < 6:
			status = "HUMAN"
		}
		doors = append(doors, fmt.Sprintf(`{"door":"door%02d","status":%q,"detail":"cause %02d %s","use":"tool%02d run \"<arg>\" --flag %s"}`,
			i, status, i, strings.Repeat("d", 200), i, strings.Repeat("u", 200)))
	}
	var models []tooltopology.ModelLane
	for i := 0; i < 30; i++ {
		models = append(models, tooltopology.ModelLane{Launcher: fmt.Sprintf("claude-lane%02d", i), Route: fmt.Sprintf("provider/model-%02d", i)})
	}
	if _, err := tooltopology.Refresh(home, tooltopology.Inputs{
		DoorsJSON:       []byte("[" + strings.Join(doors, ",") + "]"),
		DoorsObservedAt: fixedNow.Add(-time.Hour),
		Models:          models,
		ModelsObserved:  true,
	}, fixedNow); err != nil {
		t.Fatal(err)
	}
	seedCapabilityNodes(t, home)
	return home
}

func liveStartText(t *testing.T, home, harnessName string) string {
	t.Helper()
	t.Setenv(SessionPackEnv, "")
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	deps := baseDeps()
	deps.HomePath = home
	res, err := Run(Fixture{Hook: "session-start", Harness: harnessName, Cwd: repo, RepoKind: "control_plane", Live: true}, deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	return res.ContextOutput
}

// The ceiling holds at runtime whatever the home holds: a real-shaped model
// whose rules are past the old per-part budgets, and a model many times the
// ceiling, each beside a forty-door map. Before the runtime budget the
// real-shaped case composed to more than 10,000 bytes.
func TestSessionStartStaysUnderTheCeilingWhateverTheHomeHolds(t *testing.T) {
	if SessionStartMaxBytes > 9000 || SessionStartPreviewBytes != 2000 {
		t.Fatalf("ceiling %d / preview %d: Claude Code keeps 10,000 bytes and previews 2,000; the ceiling keeps a margin under it",
			SessionStartMaxBytes, SessionStartPreviewBytes)
	}
	for name, model := range map[string]string{
		"real-shaped rules": budgetModel(28),
		"rules far past it": budgetModel(400),
	} {
		for _, harnessName := range []string{"claude_code", "codex"} {
			t.Run(name+"/"+harnessName, func(t *testing.T) {
				home := fortyDoorHome(t)
				writeHookOperatorModel(t, home, model)
				text := liveStartText(t, home, harnessName)
				t.Logf("%s: %d bytes (model %d bytes)", harnessName, len(text), len(model))
				if len(text) > SessionStartMaxBytes {
					t.Fatalf("session-start text is %d bytes, ceiling %d", len(text), SessionStartMaxBytes)
				}
				head := text[:SessionStartPreviewBytes]
				for _, want := range []string{
					"Ask Compound first, not memory: `compound ask \"<question>\"`",
					"Defined processes are capability nodes of kind `procedure`: `compound capability resolve --harness " + harnessName,
					"## Operator model",
					"## Standing constraints for agents",
					"- Rule 1 of Standing constraints for agents",
					"- Rule 5 of Standing constraints for agents",
				} {
					if !strings.Contains(head, want) {
						t.Fatalf("%q is not inside the first %d bytes:\n%s", want, SessionStartPreviewBytes, head)
					}
				}
				if !strings.Contains(text, "## Door map") {
					t.Fatalf("door map header lost:\n%s", text)
				}
				lawsOrPointer := strings.Contains(text, "Tier-0 constitution: Laws") ||
					strings.Contains(text, "Tier-0 constitution laws are left out here to fit the session start; `compound orient --harness "+harnessName)
				if !lawsOrPointer {
					t.Fatalf("neither the laws nor the line naming the command that prints them:\n%s", text)
				}
				if name != "real-shaped rules" {
					if !strings.Contains(text, "Not served here, for lack of room: rules ") || !strings.Contains(text, "Full text in config/operator-model.md") {
						t.Fatalf("rule sections left out must be named with the file that holds them:\n%s", text[len(text)-600:])
					}
					return
				}
				for _, want := range []string{"- Rule 28 of Standing constraints for agents", "## How to write to him", "- Rule 8 of Standing decisions"} {
					if !strings.Contains(text, want) {
						t.Fatalf("rule text %q was dropped while the door map's passing recipes stayed", want)
					}
				}
				for i := 0; i < 6; i++ {
					if !strings.Contains(text, fmt.Sprintf("door%02d: cause %02d", i, i)) {
						t.Fatalf("failing or human-only door%02d lost:\n%s", i, text)
					}
				}
				if !strings.Contains(text, tooltopology.DoorMapShortenedLine) {
					t.Fatalf("a shortened door map must name `compound doors show`:\n%s", text)
				}
			})
		}
	}
}

// Rules that do not fit whole still reach the session start: every heading,
// every rule opening, each cut rule ending in its number.
func TestSessionStartServesEveryRuleHeadingAndOpeningWhenTheRulesDoNotFit(t *testing.T) {
	home := fortyDoorHome(t)
	writeHookOperatorModel(t, home, budgetModel(55))
	text := liveStartText(t, home, "claude_code")
	if len(text) > SessionStartMaxBytes {
		t.Fatalf("session-start text is %d bytes, ceiling %d", len(text), SessionStartMaxBytes)
	}
	for _, want := range []string{
		"- Rule 1 of Standing constraints for agents", "- Rule 55 of Standing constraints for agents",
		"## Standing decisions\n- Rule 1 of Standing decisions", "- Rule 8 of Standing decisions",
		"## Who\n- Rule 1 of Who", "- Rule 10 of Who", "`compound rules show ",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q missing: every heading and rule opening must be served:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Not served here") {
		t.Fatalf("no rule may be left out while openings fit:\n%s", text)
	}
}

func TestClaudeSessionStartKeepsAllRuleOpeningsWithT3AndLongPaths(t *testing.T) {
	home := fortyDoorHome(t)
	var model strings.Builder
	var openings []string
	for section, count := range []int{25, 10, 24, 28, 11, 6, 2} {
		fmt.Fprintf(&model, "## Section %d covering one group of standing instructions\n", section+1)
		for n := 1; n <= count; n++ {
			opening := fmt.Sprintf("- Rule %d.%d applies to every agent", section+1, n)
			openings = append(openings, opening)
			fmt.Fprintln(&model, opening, "working in this repository and describes what to do next.")
		}
	}
	writeHookOperatorModel(t, home, model.String())
	t3ThreadID = func() string { return "thread-example" }
	t.Cleanup(func() { t3ThreadID = func() string { return "" } })
	fx := Fixture{Harness: "claude_code", Live: true, Cwd: strings.Repeat("/checkout", 18)}
	deps := baseDeps()
	deps.HomePath = home
	text := composeSessionStart(fx, deps, fixedNow)
	if len(text) > SessionStartMaxBytes || strings.Contains(text, "Not served here") {
		t.Fatalf("session start at %d bytes lost rules or exceeded the limit:\n%s", len(text), text[max(0, len(text)-900):])
	}
	for _, want := range append(openings, "Waits: a foreground", "needs no `t3_background_wait`", "compound doors show", "compound rules show") {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q from session start", want)
		}
	}
}
