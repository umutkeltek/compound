package contract

import (
	"path/filepath"
	"slices"
	"strings"
)

const (
	orientBriefNamedNotesHead = "- Also picked, by file name only (open what fits): "
	orientBriefNamedNotesMax  = 300
)

func unshownPicks(recall OrientBriefRecall, shown []BriefNote) []BriefNote {
	seen := map[string]bool{}
	for _, list := range [][]BriefNote{shown, recall.NotesBeforePicker} {
		for _, n := range list {
			seen[briefNoteKey(n)] = true
		}
	}
	var out []BriefNote
	for _, list := range [][]BriefNote{recall.Notes, recall.NotesNamed} {
		for _, n := range list {
			if key := briefNoteKey(n); !seen[key] && n.Marker == "" && recall.NotesBeforePicker != nil {
				seen[key] = true
				out = append(out, n)
			}
		}
	}
	return out
}

func namedNotesLine(picks, shown []BriefNote, room int) (string, []BriefNote) {
	headed := map[string]bool{}
	for _, n := range shown {
		headed[n.Dir] = true
	}
	line, room := orientBriefNamedNotesHead, min(room, orientBriefNamedNotesMax)
	var named []BriefNote
	for _, n := range picks {
		name := sanitizeBriefText(n.File)
		if !headed[n.Dir] {
			name = sanitizeBriefText(shortHomePath(filepath.Join(n.Dir, n.File)))
		}
		if len(named) > 0 {
			name = ", " + name
		}
		if len(line)+len(name) <= room {
			line += name
			named = append(named, n)
		}
	}
	if len(named) == 0 {
		return "", nil
	}
	return line, named
}

func withNamedNotes(body []string, notesAt, noteLines int, line string) []string {
	if noteLines > 0 {
		return slices.Insert(body, notesAt+noteLines, line)
	}
	return slices.Insert(body, notesAt, strings.TrimPrefix(line, "- "), "")
}

func (b *briefValidity) stillTrue(list []BriefNote) []BriefNote {
	var out []BriefNote
	for _, n := range list {
		res := b.view.resolve(briefNoteKey(n))
		if res.replacement != "" {
			note, ok := b.noteAt(res.replacement)
			if !ok {
				continue
			}
			n, res = note, b.view.resolve(res.replacement)
		}
		if noteValidityMarker(res, b.in.now) == "" {
			out = append(out, n)
		}
	}
	return out
}
