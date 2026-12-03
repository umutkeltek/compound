package ask

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/contract"
)

func TestAQuestionAboutARulingIsAnsweredWithTheRuleAndTheNote(t *testing.T) {
	homePath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(homePath, "observed"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	question := "may an agent click allow on a permission window"
	var asked []string
	recall := func(q string) contract.QuestionRecall {
		asked = append(asked, q)
		return contract.QuestionRecall{
			Rules: []contract.QuestionRule{{Address: "1.18", Heading: "Standing constraints for agents", Text: "An agent may click Allow on a permission window.", Part: true}},
			Notes: []contract.MemoryTreeHit{{Branch: "Rulings", Topic: "Machine", Title: "Allow windows agents may click", Date: now, Line: "agents may click Allow", Path: "/notes/allow-windows.md"}},
			Words: []contract.WordsHit{{Day: "2026-12-01", Page: "words-machine", Statement: "Agents may allow anything."}},
		}
	}
	var out, errOut bytes.Buffer
	code := Main([]string{question}, &out, &errOut, Options{Home: homePath, Now: func() time.Time { return now }, Recall: recall})
	text := out.String()
	if code != 0 || len(asked) != 1 || asked[0] != question {
		t.Fatalf("exit %d, recall asked %q\n%s%s", code, asked, text, errOut.String())
	}
	for _, want := range []string{
		"- rule 1.18, Standing constraints for agents: An agent may click Allow on a permission window. (one part; `compound rules show 1.18` prints the whole rule)",
		"- note: Rulings › Machine › Allow windows agents may click (2026-12-03)\n    agents may click Allow\n    /notes/allow-windows.md",
		"- his words, 2026-12-01 (words-machine): Agents may allow anything.",
		"command: compound rules show 1.18\n",
		"fresh: ",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q missing:\n%s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(homePath, filepath.FromSlash(MissLogFile))); err == nil {
		t.Fatal("a recalled answer must not be logged as a miss")
	}

	notesOnly := func(string) contract.QuestionRecall {
		return contract.QuestionRecall{Notes: []contract.MemoryTreeHit{{Title: "Store rejection", Path: "/notes/x.md"}}}
	}
	out.Reset()
	if code := Main([]string{"what happens when the store rejects it"}, &out, &errOut, Options{Home: homePath, Now: func() time.Time { return now }, Recall: notesOnly}); code != 0 ||
		!strings.Contains(out.String(), "command: compound memory tree find 'what happens when the store rejects it'\n") {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}

	out.Reset()
	empty := func(string) contract.QuestionRecall { return contract.QuestionRecall{} }
	if code := Main([]string{"what is the weather in paris tomorrow"}, &out, &errOut, Options{Home: homePath, Now: func() time.Time { return now }, Recall: empty}); code != 1 ||
		!strings.Contains(out.String(), "no answer; the miss is logged") {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
}
