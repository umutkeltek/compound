package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	BriefServedSchema = "compound.brief-served.v1"
	BriefServedRelDir = "observed/brief-served"
)

type OrientBriefServed struct {
	Notes               []BriefNote
	Picked              []BriefNote
	Named               []BriefNote
	MemoryRefs          []string
	Knowledge           []BriefServedKnowledge
	KnowledgeMS         float64
	KnowledgeBytes      int
	KnowledgeCandidates int
	KnowledgeProblems   []string
	KnowledgeTimedOut   bool
	TaskFacets          []string
}

type BriefServedKnowledge struct {
	ID    string   `json:"id"`
	Score float64  `json:"score"`
	Why   []string `json:"why"`
	Flags []string `json:"flags,omitempty"`
}

type BriefServedRecord struct {
	Schema              string                 `json:"schema"`
	At                  string                 `json:"at"`
	PackID              string                 `json:"pack_id"`
	Harness             string                 `json:"harness"`
	Cwd                 string                 `json:"cwd"`
	TaskSHA             string                 `json:"task_sha"`
	Notes               []string               `json:"notes"`
	Picked              []string               `json:"picked"`
	Named               []string               `json:"named,omitempty"`
	MemoryRefs          []string               `json:"memory_refs"`
	BriefBytes          int                    `json:"brief_bytes"`
	Knowledge           []BriefServedKnowledge `json:"knowledge"`
	KnowledgeMS         float64                `json:"knowledge_ms"`
	KnowledgeBytes      int                    `json:"knowledge_bytes"`
	KnowledgeCandidates int                    `json:"knowledge_candidates"`
	KnowledgeProblems   []string               `json:"knowledge_problems,omitempty"`
	KnowledgeTimedOut   bool                   `json:"knowledge_timed_out,omitempty"`
	TaskFacets          []string               `json:"task_facets"`
}

func briefDecisionLine(d BriefMemoryItem) string {
	return clipBytes(sanitizeBriefText("The user's decision ["+d.Ref+"]: "+d.Text), orientBriefDecisionLineMax)
}

func briefLessonLine(l BriefMemoryItem) string {
	label := "Lesson: "
	if l.AgentJudged {
		label = "Agent-judged lesson: "
	}
	return briefLine(label + l.Text + " [" + l.Ref + "]")
}

func orientBriefServed(recall OrientBriefRecall, shown []BriefNote, written []string, noteLines int) OrientBriefServed {
	out := OrientBriefServed{Notes: []BriefNote{}, Picked: []BriefNote{}, MemoryRefs: []string{}}
	printed := append([]BriefNote(nil), shown...)
	sort.SliceStable(printed, func(i, j int) bool { return printed[i].DirOrder < printed[j].DirOrder })
	line, lastDir := 0, ""
	for i, note := range printed {
		if i == 0 || note.Dir != lastDir {
			line++
			lastDir = note.Dir
		}
		line++
		if line > noteLines {
			break
		}
		out.Notes = append(out.Notes, note)
	}
	if recall.NotesBeforePicker != nil {
		before := map[string]bool{}
		for _, n := range recall.NotesBeforePicker {
			before[briefNoteKey(n)] = true
		}
		for _, n := range out.Notes {
			if !before[briefNoteKey(n)] {
				out.Picked = append(out.Picked, n)
			}
		}
	}
	lines := map[string]bool{}
	for _, l := range written {
		lines[l] = true
	}
	for _, d := range recall.Decisions {
		if lines["- "+briefDecisionLine(d)] {
			out.MemoryRefs = append(out.MemoryRefs, d.Ref)
		}
	}
	for _, l := range recall.Lessons {
		if lines["- "+briefLessonLine(l)] {
			out.MemoryRefs = append(out.MemoryRefs, l.Ref)
		}
	}
	return out
}

func NewBriefServedRecord(in OrientBriefInput, served OrientBriefServed, brief string) BriefServedRecord {
	sum := sha256.Sum256([]byte(in.Input.Task))
	rec := BriefServedRecord{
		Schema:              BriefServedSchema,
		At:                  in.Now.UTC().Format(time.RFC3339),
		PackID:              strings.TrimSpace(in.Pack.ID),
		Harness:             in.Input.Harness,
		Cwd:                 in.Input.Cwd,
		TaskSHA:             hex.EncodeToString(sum[:])[:16],
		Notes:               []string{},
		Picked:              []string{},
		MemoryRefs:          append([]string{}, served.MemoryRefs...),
		BriefBytes:          len(brief),
		Knowledge:           append([]BriefServedKnowledge{}, served.Knowledge...),
		KnowledgeMS:         served.KnowledgeMS,
		KnowledgeBytes:      served.KnowledgeBytes,
		KnowledgeCandidates: served.KnowledgeCandidates,
		KnowledgeProblems:   boundProblems(served.KnowledgeProblems),
		KnowledgeTimedOut:   served.KnowledgeTimedOut,
		TaskFacets:          append([]string{}, served.TaskFacets...),
	}
	for _, n := range served.Notes {
		rec.Notes = append(rec.Notes, briefNoteKey(n))
	}
	for _, n := range served.Picked {
		rec.Picked = append(rec.Picked, briefNoteKey(n))
	}
	for _, n := range served.Named {
		rec.Named = append(rec.Named, briefNoteKey(n))
	}
	return rec
}

func AppendBriefServed(homePath string, rec BriefServedRecord) error {
	if strings.TrimSpace(homePath) == "" {
		return fmt.Errorf("no COMPOUND_HOME")
	}
	at, err := time.Parse(time.RFC3339, rec.At)
	if err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	dir := filepath.Join(homePath, filepath.FromSlash(BriefServedRelDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, at.UTC().Format("2006-01-02")+".ndjson"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func RecordBriefServed(in OrientBriefInput, served OrientBriefServed, brief string, stderr io.Writer) {
	if err := AppendBriefServed(in.HomePath, NewBriefServedRecord(in, served, brief)); err != nil {
		fmt.Fprintf(stderr, "compound: brief-served record not written: %v\n", err)
	}
}

func BriefNoteDirs(homePath, cwd string) ([]string, error) {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for _, d := range briefNoteDirs(cfg, cwd) {
		d = filepath.Clean(strings.TrimSpace(d))
		if d == "." || !filepath.IsAbs(d) || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out, nil
}
