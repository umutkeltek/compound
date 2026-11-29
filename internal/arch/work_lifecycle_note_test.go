package arch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var workLifecycleMapEdge = regexp.MustCompile(`([A-Za-z]+) → ([a-z, ]+)\.`)

func workLifecycleMapEdges(doc string) ([]string, bool) {
	for _, line := range strings.Split(doc, "\n") {
		if !strings.HasPrefix(line, "| Work envelope") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 4 {
			return nil, false
		}
		var edges []string
		for _, match := range workLifecycleMapEdge.FindAllStringSubmatch(cells[2], -1) {
			targets := strings.ReplaceAll(match[2], " or ", ", ")
			for _, to := range strings.Split(targets, ",") {
				if to = strings.TrimSpace(to); to != "" {
					edges = append(edges, strings.ToLower(match[1])+" -> "+to)
				}
			}
		}
		sort.Strings(edges)
		return edges, len(edges) > 0
	}
	return nil, false
}

func TestWorkLifecycleMapListsEveryGraphEdge(t *testing.T) {
	root := clockGuardRepoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "internal", "work", "transitions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var graph map[string][]string
	if err := json.Unmarshal(raw, &graph); err != nil {
		t.Fatal(err)
	}
	var want []string
	for from, targets := range graph {
		for _, to := range targets {
			want = append(want, from+" -> "+to)
		}
	}
	sort.Strings(want)
	doc, err := os.ReadFile(filepath.Join(root, "docs", "architecture", "state-machines.md"))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := workLifecycleMapEdges(string(doc))
	if !ok {
		t.Fatal("docs/architecture/state-machines.md has no Work envelope row with edges")
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the Work envelope row in docs/architecture/state-machines.md and internal/work/transitions.json differ\nrow:\n  %s\ngraph:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	note, err := os.ReadFile(filepath.Join(root, "docs", "architecture", "runtime.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(note), "Work lifecycle note:") || !strings.Contains(string(note), "state-machines.md") {
		t.Fatal("docs/architecture/runtime.md lost its Work lifecycle note or its pointer to state-machines.md")
	}
}

func TestWorkLifecycleMapEdgesParse(t *testing.T) {
	doc := "| Other | a | b |\n| Work envelope, x | Ready → claimed, held or cancelled. Held → ready or cancelled. | boundary |\n"
	got, ok := workLifecycleMapEdges(doc)
	if want := "held -> cancelled|held -> ready|ready -> cancelled|ready -> claimed|ready -> held"; !ok || strings.Join(got, "|") != want {
		t.Fatalf("edges = %q ok=%v, want %q", strings.Join(got, "|"), ok, want)
	}
	if _, ok := workLifecycleMapEdges("no table here"); ok {
		t.Fatal("a document without the row must not parse")
	}
}
