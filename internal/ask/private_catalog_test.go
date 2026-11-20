package ask

import (
	"bytes"
	"strings"
	"testing"
)

const privateCatalogFixture = `schema_version: compound.ask_private_catalog.v0.1
entries:
  - id: private.lanes.room
    command: lanes
    line: lane-tool --dry-run
    run: false
    note: a private tool outside Compound; run it yourself
    summary: which lane has the most room and why
    questions:
      - which lane has the most room
      - where should the next job run
    aliases: [lane room, most room]
  - id: private.wrong
    command: lanes
    line: lane-tool --apply
    run: true
    summary: refused, a private entry never runs
    questions:
      - apply the lane change now
      - change the lanes now
`

func askMain(t *testing.T, homePath string, args ...string) (string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Main(args, &out, &errOut, Options{Home: homePath, Run: true})
	return out.String() + errOut.String(), code
}

func TestPrivateCatalogAnswersButIsNeverListedOrRun(t *testing.T) {
	homePath := t.TempDir()
	writeFile(t, homePath, PrivateCatalogFile, privateCatalogFixture)

	out, code := askMain(t, homePath, "which lane has the most room")
	if code != 0 || !strings.Contains(out, "answer: run `lane-tool --dry-run`") ||
		!strings.Contains(out, "(not run: a private tool outside Compound; run it yourself)") {
		t.Fatalf("private entry not answered as a printed line (exit %d):\n%s", code, out)
	}

	list, _ := askMain(t, homePath, "--list")
	for _, private := range []string{"private.", "lane-tool"} {
		if strings.Contains(list, private) {
			t.Fatalf("--list printed private entry text %q", private)
		}
	}

	json, _ := askMain(t, homePath, "--json", "apply the lane change now")
	if strings.Contains(json, `"entry": "private.wrong"`) || !strings.Contains(json, "a private entry is never run") {
		t.Fatalf("a private entry marked run: true must be refused and reported:\n%s", json)
	}
}

func TestPrivateCatalogProblemsNeverStopThePublicCatalog(t *testing.T) {
	for name, body := range map[string]string{
		"broken yaml":  "entries: [",
		"wrong schema": "schema_version: compound.ask_catalog.v0.1\nentries: []\n",
		"public id":    strings.Replace(privateCatalogFixture, "id: private.lanes.room", "id: schedule.list", 1),
	} {
		t.Run(name, func(t *testing.T) {
			homePath := t.TempDir()
			writeFile(t, homePath, PrivateCatalogFile, body)
			c, err := LoadCatalog()
			if err != nil {
				t.Fatal(err)
			}
			merged, problems := WithHomeEntries(c, homePath)
			if len(problems) == 0 {
				t.Fatalf("problem not reported")
			}
			if len(merged.Entries) < len(c.Entries) {
				t.Fatalf("public entries lost")
			}
			if e, ok := merged.Entry("schedule.list"); !ok || !strings.HasPrefix(e.Line, "compound schedule") {
				t.Fatalf("a private entry replaced a public one: %+v", e)
			}
		})
	}
	c, _ := LoadCatalog()
	if merged, problems := WithHomeEntries(c, t.TempDir()); len(problems) != 0 || len(merged.Entries) != len(c.Entries) {
		t.Fatalf("a home without the file must change nothing: %v", problems)
	}
}
