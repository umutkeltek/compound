package contract

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
)

const noteValidityMarkUsage = "usage: compound memory note-validity mark <note path> --status current|replaced|partly|ended --by ACTOR --evidence TEXT [--now-true TEXT] [--replaced-by NOTE[,NOTE]] [--since YYYY-MM-DD] [--ledger DIR] (a verdict someone checked against the real system; judges do not overwrite it until the note changes)"

type NoteMark struct {
	Note       string
	Status     string
	NowTrue    string
	ReplacedBy []string
	Since      string
	By         string
	Evidence   string
}

func MarkNoteVerdict(dir string, mark NoteMark, now time.Time) (NoteValidityRecord, error) {
	by, evidence := strings.TrimSpace(mark.By), strings.TrimSpace(mark.Evidence)
	if by == "" || evidence == "" {
		return NoteValidityRecord{}, errors.New("mark needs --by and --evidence (what was checked, and where)")
	}
	switch mark.Status {
	case NoteStatusCurrent, NoteStatusReplaced, NoteStatusPartly, NoteStatusEnded:
	default:
		return NoteValidityRecord{}, fmt.Errorf("mark status %q is not one of current, replaced, partly, ended", mark.Status)
	}
	abs, err := filepath.Abs(strings.TrimSpace(mark.Note))
	if err != nil {
		return NoteValidityRecord{}, err
	}
	abs = filepath.Clean(abs)
	hash, err := NoteFileHash(abs)
	if err != nil {
		return NoteValidityRecord{}, err
	}
	var targets []string
	for _, raw := range mark.ReplacedBy {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		target, err := filepath.Abs(raw)
		if err != nil {
			return NoteValidityRecord{}, err
		}
		target = filepath.Clean(target)
		if target == abs {
			return NoteValidityRecord{}, errors.New("a note cannot replace itself")
		}
		if _, err := NoteFileHash(target); err != nil {
			return NoteValidityRecord{}, fmt.Errorf("replacement note unreadable: %w", err)
		}
		targets = append(targets, target)
	}
	if len(targets) > 0 && mark.Status != NoteStatusReplaced && mark.Status != NoteStatusPartly {
		return NoteValidityRecord{}, errors.New("--replaced-by goes with status replaced or partly")
	}
	rec := NoteValidityRecord{
		Note: abs, NoteHash: hash, Status: mark.Status, ReplacedBy: targets, NowTrue: mark.NowTrue,
		Since: mark.Since, By: by, Basis: NoteBasisChecked, Reason: clipBytes(sanitizeBriefText(evidence), 500),
	}
	if mark.Status == NoteStatusEnded {
		rec.EndedOn = mark.Since
	}
	return AppendNoteValidityRecord(dir, rec, now)
}

func runNoteMarkCLI(homePath string, args []string, stdout, stderr io.Writer) int {
	mark, ledger, help, problem := parseNoteMarkArgs(args)
	if help {
		fmt.Fprintln(stdout, noteValidityMarkUsage)
		return 0
	}
	if problem != "" {
		return cliRefuse(stderr, problem, noteValidityMarkUsage)
	}
	rec, dir, err := MarkNoteVerdictInHome(homePath, ledger, mark, time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintf(stdout, "marked %s as %s, checked by %s (record %s in %s)\n", rec.Note, rec.Status, rec.By, rec.ID, dir)
	return 0
}

func parseNoteMarkArgs(args []string) (NoteMark, string, bool, string) {
	if cliHelp(args) {
		return NoteMark{}, "", true, ""
	}
	f, problem := parseCLIFlags(args, []string{"--status", "--by", "--evidence", "--now-true", "--replaced-by", "--since", "--ledger"}, nil)
	switch {
	case problem != "":
	case len(f.pos) != 1:
		problem = "mark takes exactly one note path"
	case strings.TrimSpace(f.values["--status"]) == "":
		problem = "mark needs --status"
	case strings.TrimSpace(f.values["--by"]) == "" || strings.TrimSpace(f.values["--evidence"]) == "":
		problem = "mark needs --by and --evidence"
	case f.values["--since"] != "" && validNoteDate(f.values["--since"]) == "":
		problem = "--since must be a date like 2026-01-31"
	}
	if problem != "" {
		return NoteMark{}, "", false, problem
	}
	var targets []string
	if raw := strings.TrimSpace(f.values["--replaced-by"]); raw != "" {
		targets = strings.Split(raw, ",")
	}
	return NoteMark{
		Note: f.pos[0], Status: strings.TrimSpace(f.values["--status"]), NowTrue: f.values["--now-true"],
		ReplacedBy: targets, Since: f.values["--since"], By: f.values["--by"], Evidence: f.values["--evidence"],
	}, f.values["--ledger"], false, ""
}

func MarkNoteVerdictInHome(homePath, ledgerOverride string, mark NoteMark, now time.Time) (NoteValidityRecord, string, error) {
	if mark.Since != "" && validNoteDate(mark.Since) == "" {
		return NoteValidityRecord{}, "", errors.New("--since must be a date like 2026-01-31")
	}
	dir, err := noteValidityHomeLedger(homePath, ledgerOverride)
	if err != nil {
		return NoteValidityRecord{}, "", err
	}
	rec, err := MarkNoteVerdict(dir, mark, now)
	return rec, dir, err
}

func UndoNoteVerdictInHome(homePath, ledgerOverride, note, by, reason string, now time.Time) (NoteValidityRecord, string, error) {
	dir, err := noteValidityHomeLedger(homePath, ledgerOverride)
	if err != nil {
		return NoteValidityRecord{}, "", err
	}
	rec, err := UndoNoteVerdict(dir, note, by, reason, now)
	return rec, dir, err
}

func noteValidityHomeLedger(homePath, override string) (string, error) {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		return "", err
	}
	return NoteValidityLedgerDir(homePath, cfg.Validity, override)
}
