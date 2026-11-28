package contract

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

const (
	briefValidityNowTrueMax   = 60
	briefValidityPointerMax   = 80
	briefValidityCorrectDays  = 7
	briefValidityCorrectionsF = "Memory corrections in the last 7 days: %d. compound memory changes --since 7d"
)

type briefValidityInput struct {
	home    string
	cfg     MemoryNotesConfig
	dirs    []string
	notes   map[string]BriefNote
	reserve func() []briefDoc
	now     time.Time
}

var briefNoteReserveRank = briefRank{minShared: 2, relative: 0.45, normalize: true}

func noteReserve(dirs []string, query map[string]bool, sem briefSemantic, now time.Time) func() []briefDoc {
	return func() []briefDoc {
		docs, _, _ := readNoteDocs(dirs, now)
		opt := briefNoteReserveRank
		if scores := sem.scores(docs, meaningKeyNote); len(scores) > 0 {
			opt.sem, opt.semGate = scores, briefNoteMeaningGate
		}
		return rankBriefDocs(docs, query, opt)
	}
}

func applyBriefNoteValidity(homePath string, input Input, query map[string]bool, sem briefSemantic, now time.Time, set *briefNoteSet) string {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil || cfg.Validity == nil {
		return ""
	}
	dirs := briefNoteDirs(cfg, input.Cwd)
	in := briefValidityInput{home: homePath, cfg: cfg, dirs: dirs, reserve: noteReserve(dirs, query, sem, now), now: now}
	dir, err := NoteValidityLedgerDir(in.home, in.cfg.Validity, "")
	if err != nil {
		set.problems = append(set.problems, "Note verdicts unreadable: "+err.Error())
		return ""
	}
	ledger, err := LoadNoteValidityLedger(dir)
	if err != nil {
		set.problems = append(set.problems, "Note verdicts unreadable: "+err.Error())
		return ""
	}
	if len(ledger.Records) == 0 {
		return ""
	}
	b := &briefValidity{view: newNoteValidityView(ledger), in: in, order: map[string]int{}}
	for i, d := range in.dirs {
		d = filepath.Clean(strings.TrimSpace(d))
		if _, ok := b.order[d]; !ok {
			b.order[d] = i
		}
	}
	set.notes = b.apply(set.notes)
	if set.before != nil {
		set.before = b.apply(set.before)
	}
	if n := recentNoteCorrections(ledger, in.now); n > 0 {
		return fmt.Sprintf(briefValidityCorrectionsF, n)
	}
	return ""
}

type briefValidity struct {
	view     *noteValidityView
	in       briefValidityInput
	order    map[string]int
	reserved []briefDoc
	loaded   bool
}

func briefNoteKey(n BriefNote) string {
	return filepath.Join(n.Dir, n.File)
}

func (b *briefValidity) apply(list []BriefNote) []BriefNote {
	chosen := map[string]bool{}
	for _, n := range list {
		chosen[briefNoteKey(n)] = true
	}
	used := map[string]bool{}
	reserveAt := 0
	nextReserve := func() (BriefNote, bool) {
		if !b.loaded {
			b.loaded = true
			if b.in.reserve != nil {
				b.reserved = b.in.reserve()
			}
		}
		for ; reserveAt < len(b.reserved); reserveAt++ {
			key := filepath.Clean(b.reserved[reserveAt].key)
			if chosen[key] || used[key] {
				continue
			}
			res := b.view.resolve(key)
			if res.hasVerdict && res.verdict.Status == NoteStatusReplaced {
				continue
			}
			note, ok := b.noteAt(key)
			if !ok {
				continue
			}
			used[key] = true
			reserveAt++
			return b.marked(note, res), true
		}
		return BriefNote{}, false
	}
	out := make([]BriefNote, 0, len(list))
	for _, n := range list {
		key := briefNoteKey(n)
		res := b.view.resolve(key)
		if res.replacement != "" {
			if !chosen[res.replacement] && !used[res.replacement] {
				if note, ok := b.noteAt(res.replacement); ok {
					used[res.replacement] = true
					out = append(out, b.marked(note, b.view.resolve(res.replacement)))
					continue
				}
			}
			if fill, ok := nextReserve(); ok {
				out = append(out, fill)
			}
			continue
		}
		if used[key] {
			continue
		}
		used[key] = true
		n.DirOrder = b.dirOrder(n.Dir, n.DirOrder)
		out = append(out, b.marked(n, res))
	}
	return out
}

func (b *briefValidity) dirOrder(dir string, fallback int) int {
	if i, ok := b.order[filepath.Clean(dir)]; ok {
		return i
	}
	if fallback != 0 {
		return fallback
	}
	return len(b.in.dirs)
}

func (b *briefValidity) noteAt(path string) (BriefNote, bool) {
	path = filepath.Clean(path)
	if note, ok := b.in.notes[path]; ok {
		note.DirOrder = b.dirOrder(note.Dir, 0)
		return note, true
	}
	h := b.view.head(path)
	if h.description == "" || h.personal {
		return BriefNote{}, false
	}
	title := h.title
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), ".md")
	}
	dir := filepath.Dir(path)
	return BriefNote{Dir: dir, File: filepath.Base(path), Title: title, Line: h.description, DirOrder: b.dirOrder(dir, 0)}, true
}

func (b *briefValidity) marked(n BriefNote, res noteResolution) BriefNote {
	if marker := noteValidityMarker(res, b.in.now); marker != "" {
		n.Line = marker + " " + n.Line
	}
	return n
}

func noteValidityMarker(res noteResolution, now time.Time) string {
	if !res.hasVerdict {
		return ""
	}
	rec := res.verdict
	nowTrue := clipBytes(sanitizeBriefText(rec.NowTrue), briefValidityNowTrueMax)
	withNowTrue := func(head string) string {
		if nowTrue == "" {
			return "[" + head + "]"
		}
		return "[" + head + ": " + nowTrue + "]"
	}
	switch rec.Status {
	case NoteStatusReplaced:
		if res.replacement != "" && !res.loop {
			return ""
		}
		head := "OUT OF DATE"
		if rec.Basis == NoteBasisChecked {
			head = "OUT OF DATE (checked)"
		}
		if since := validNoteDate(rec.Since); since != "" {
			head += " since " + since
		}
		if res.pointer != "" {
			return "[" + head + ", see " + clipBytes(filepath.Base(res.pointer), briefValidityPointerMax) + "]"
		}
		return withNowTrue(head)
	case NoteStatusPartly:
		if rec.Basis == NoteBasisChecked {
			return withNowTrue("PARTLY OUT OF DATE (checked)")
		}
		return withNowTrue("PARTLY OUT OF DATE")
	case NoteStatusCheck:
		return withNowTrue("MAY BE OUT OF DATE")
	case NoteStatusEnded:
		day := validNoteDate(rec.EndedOn)
		if day == "" {
			day = validNoteDate(rec.Since)
		}
		switch {
		case day == "":
			return "[ENDED]"
		case !now.IsZero() && day > now.UTC().Format(noteValidityDateLayout):
			return "[ENDS " + day + "]"
		}
		return "[ENDED " + day + "]"
	}
	return ""
}

func recentNoteCorrections(ledger *NoteValidityLedger, now time.Time) int {
	if ledger == nil || now.IsZero() {
		return 0
	}
	from := now.Add(-briefValidityCorrectDays * 24 * time.Hour)
	notes := map[string]bool{}
	for _, rec := range ledger.Records {
		if !noteStatusCorrects(rec.Status) || ledger.Undone(rec.ID) {
			continue
		}
		at := rec.atTime()
		if at.Before(from) || at.After(now) {
			continue
		}
		notes[rec.Note] = true
	}
	return len(notes)
}

func withNoteCorrections(body, notes, offers []string, line string, budget int) []string {
	if line == "" || len(offers) == 0 {
		return body
	}
	at := -1
	for i, l := range body {
		if l == offers[0] {
			at = i
			break
		}
	}
	if at < 1 || body[at-1] != "" {
		return body
	}
	insert := []string{line}
	if len(notes) > 0 {
		at--
	} else {
		insert = append(insert, "")
	}
	size := 0
	for _, l := range append(append([]string(nil), body...), insert...) {
		size += len(l) + 1
	}
	if size > budget {
		return body
	}
	return append(append(append([]string(nil), body[:at]...), insert...), body[at:]...)
}
