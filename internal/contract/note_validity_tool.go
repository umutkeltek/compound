package contract

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"compound/internal/home"
)

const (
	NoteVerdictToolName         = "compound_note_validity_record"
	NoteVerdictToolAckSchema    = "compound.note-validity.record-ack.v1"
	mcpMaxNoteValidityPathChars = 4096
	mcpMaxNoteValidityTextChars = 500
	mcpMaxNoteValidityByChars   = 256
	mcpMaxNoteValidityTargets   = 8
)

var (
	mcpNoteValidityActionPattern = regexp.MustCompile(`^(mark|undo)$`)
	mcpNoteValidityStatusPattern = regexp.MustCompile(`^(current|replaced|partly|ended)$`)
	mcpNoteValidityDatePattern   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	mcpNoteValidityPathPattern   = regexp.MustCompile(`^/\S(?:.*\S)?$`)
	mcpNoteValidityTargetPattern = regexp.MustCompile(`^/[^,\s](?:[^,\n]*[^,\s])?$`)
	noteToolByPattern            = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
)

type mcpNoteValidityInput struct {
	Action     string   `json:"action"`
	Note       string   `json:"note"`
	By         string   `json:"by"`
	Status     *string  `json:"status,omitempty"`
	Evidence   *string  `json:"evidence,omitempty"`
	Reason     *string  `json:"reason,omitempty"`
	NowTrue    *string  `json:"now_true,omitempty"`
	ReplacedBy []string `json:"replaced_by,omitempty"`
	Since      *string  `json:"since,omitempty"`
}

type mcpNoteValidityAck struct {
	Schema         string `json:"schema"`
	Action         string `json:"action"`
	ID             string `json:"id"`
	Note           string `json:"note"`
	Status         string `json:"status"`
	By             string `json:"by"`
	Basis          string `json:"basis,omitempty"`
	UndoOf         string `json:"undo_of,omitempty"`
	Ledger         string `json:"ledger"`
	ActionIntent   string `json:"action_intent"`
	PolicyDecision string `json:"policy_decision"`
}

type NoteVerdictGateDecision struct {
	ActionIntent   string
	PolicyDecision string
	Outcome        string
	Allowed        bool
}

type NoteVerdictGate func(command []string, cwd string, now time.Time) NoteVerdictGateDecision

func noteVerdictCommand(in mcpNoteValidityInput) []string {
	command := []string{"compound", "memory", "note-validity", in.Action, in.Note, "--by=" + in.By}
	if in.Action == "undo" {
		return append(command, "--reason="+noteToolString(in.Reason))
	}
	command = append(command, "--status="+noteToolString(in.Status), "--evidence="+noteToolString(in.Evidence))
	if in.NowTrue != nil {
		command = append(command, "--now-true="+*in.NowTrue)
	}
	if in.Since != nil {
		command = append(command, "--since="+*in.Since)
	}
	if len(in.ReplacedBy) > 0 {
		command = append(command, "--replaced-by="+strings.Join(in.ReplacedBy, ","))
	}
	return command
}

func CallNoteVerdictTool(rawArgs json.RawMessage, gate NoteVerdictGate) (string, bool) {
	var in mcpNoteValidityInput
	dec := json.NewDecoder(bytes.NewReader(rawArgs))
	dec.DisallowUnknownFields()
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		return noteVerdictToolError("missing_arguments")
	}
	if err := dec.Decode(&in); err != nil || dec.More() {
		return noteVerdictToolError("invalid_arguments")
	}
	if code := mcpNoteValidityProblem(in); code != "" {
		return noteVerdictToolError(code)
	}
	in = noteVerdictStoredText(in)
	if code := mcpNoteValidityProblem(in); code != "" {
		return noteVerdictToolError(code)
	}
	homePath, err := home.Resolve("")
	if err != nil {
		return noteVerdictToolError("home_unavailable")
	}
	now := time.Now()
	if gate == nil {
		return noteVerdictToolError("policy_unavailable")
	}
	command := noteVerdictCommand(in)
	mark, ledger, help, problem := parseNoteMarkArgs(command[4:])
	undo, undoLedger, undoHelp, undoProblem := parseNoteUndoArgs(command[4:])
	if in.Action == "undo" {
		ledger, help, problem = undoLedger, undoHelp, undoProblem
	}
	if help || problem != "" || ledger != "" {
		return noteVerdictToolError("invalid_arguments")
	}
	decision := gate(command, filepath.Dir(in.Note), now)
	if !decision.Allowed || decision.ActionIntent == "" || decision.PolicyDecision == "" {
		text, _ := json.Marshal(map[string]map[string]string{"error": {
			"code": "held_by_policy", "outcome": decision.Outcome,
			"action_intent": decision.ActionIntent, "policy_decision": decision.PolicyDecision,
		}})
		return string(text), true
	}
	var rec NoteValidityRecord
	var dir string
	if in.Action == "undo" {
		rec, dir, err = UndoNoteVerdictInHome(homePath, "", undo.Note, undo.By, undo.Reason, now)
	} else {
		rec, dir, err = MarkNoteVerdictInHome(homePath, "", mark, now)
	}
	if err != nil {
		return noteVerdictToolError("note_validity_" + in.Action + "_refused")
	}
	text, _ := json.Marshal(mcpNoteValidityAck{
		Schema: NoteVerdictToolAckSchema, Action: in.Action, ID: rec.ID, Note: rec.Note,
		Status: rec.Status, By: rec.By, Basis: rec.Basis, UndoOf: rec.UndoOf, Ledger: mcpNoteValidityLedgerRef(homePath, dir),
		ActionIntent: decision.ActionIntent, PolicyDecision: decision.PolicyDecision,
	})
	return string(text), false
}

func noteVerdictStoredText(in mcpNoteValidityInput) mcpNoteValidityInput {
	stored := func(value *string, max int) *string {
		if value == nil {
			return nil
		}
		text := clipBytes(sanitizeBriefText(*value), max)
		return &text
	}
	in.Evidence = stored(in.Evidence, mcpMaxNoteValidityTextChars)
	in.Reason = stored(in.Reason, mcpMaxNoteValidityTextChars)
	in.NowTrue = stored(in.NowTrue, noteValidityNowTrueMax)
	return in
}

func noteVerdictToolError(code string) (string, bool) {
	text, _ := json.Marshal(map[string]map[string]string{"error": {"code": code}})
	return string(text), true
}

func noteToolString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func noteToolText(value string, maxChars int, pattern *regexp.Regexp) bool {
	if strings.TrimSpace(value) == "" || value != strings.TrimSpace(value) || utf8.RuneCountInString(value) > maxChars {
		return false
	}
	return pattern == nil || pattern.MatchString(value)
}

func noteToolOptionalText(value *string, maxChars int, pattern *regexp.Regexp) bool {
	return value == nil || noteToolText(*value, maxChars, pattern)
}

func mcpNoteValidityLedgerRef(homePath, dir string) string {
	if rel, err := filepath.Rel(homePath, dir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(dir)
}

func mcpNoteValidityProblem(in mcpNoteValidityInput) string {
	switch {
	case !mcpNoteValidityActionPattern.MatchString(in.Action):
		return "invalid_action"
	case !noteToolText(in.Note, mcpMaxNoteValidityPathChars, mcpNoteValidityPathPattern):
		return "invalid_note"
	case !noteToolText(in.By, mcpMaxNoteValidityByChars, noteToolByPattern):
		return "invalid_by"
	case !noteToolOptionalText(in.NowTrue, noteValidityNowTrueMax, nil):
		return "invalid_now_true"
	case !noteToolOptionalText(in.Since, 10, mcpNoteValidityDatePattern):
		return "invalid_since"
	case len(in.ReplacedBy) > mcpMaxNoteValidityTargets:
		return "invalid_replaced_by"
	}
	for _, target := range in.ReplacedBy {
		if !noteToolText(target, mcpMaxNoteValidityPathChars, mcpNoteValidityTargetPattern) {
			return "invalid_replaced_by"
		}
	}
	if in.Action == "undo" {
		switch {
		case !noteToolOptionalText(in.Reason, mcpMaxNoteValidityTextChars, nil) || in.Reason == nil:
			return "invalid_reason"
		case in.Status != nil || in.Evidence != nil || in.NowTrue != nil || in.Since != nil || len(in.ReplacedBy) > 0:
			return "undo_takes_only_note_by_reason"
		}
		return ""
	}
	switch {
	case in.Status == nil || !mcpNoteValidityStatusPattern.MatchString(*in.Status):
		return "invalid_status"
	case in.Evidence == nil || !noteToolText(*in.Evidence, mcpMaxNoteValidityTextChars, nil):
		return "invalid_evidence"
	case in.Reason != nil:
		return "mark_takes_evidence_not_reason"
	}
	return ""
}

const NoteVerdictToolDescription = "Records a checked verdict on one memory note, the same append-only record as `compound memory note-validity mark|undo`, " +
	"in the same ledger (COMPOUND_HOME/observed/note-validity unless memory-notes.yaml names another). " +
	"action=mark needs status (current|replaced|partly|ended), by and evidence (what you checked on the real system); " +
	"action=undo needs by and reason and pins the note current until it changes. The note file is never edited."

func NoteVerdictToolSchema() map[string]interface{} {
	path := map[string]interface{}{"type": "string", "minLength": 2, "maxLength": mcpMaxNoteValidityPathChars, "pattern": mcpNoteValidityPathPattern.String()}
	textPattern := `^\S(?:[\s\S]*\S)?$`
	text := map[string]interface{}{"type": "string", "minLength": 1, "maxLength": mcpMaxNoteValidityTextChars, "pattern": textPattern}
	nowTrue := map[string]interface{}{"type": "string", "minLength": 1, "maxLength": noteValidityNowTrueMax, "pattern": textPattern}
	target := map[string]interface{}{"type": "string", "minLength": 2, "maxLength": mcpMaxNoteValidityPathChars, "pattern": mcpNoteValidityTargetPattern.String()}
	return map[string]interface{}{
		"type": "object", "additionalProperties": false, "required": []string{"action", "note", "by"},
		"properties": map[string]interface{}{
			"action":      map[string]interface{}{"type": "string", "enum": []string{"mark", "undo"}},
			"note":        path,
			"by":          map[string]interface{}{"type": "string", "minLength": 1, "maxLength": mcpMaxNoteValidityByChars, "pattern": noteToolByPattern.String()},
			"status":      map[string]interface{}{"type": "string", "enum": []string{"current", "replaced", "partly", "ended"}},
			"evidence":    text,
			"reason":      text,
			"now_true":    nowTrue,
			"replaced_by": map[string]interface{}{"type": "array", "maxItems": mcpMaxNoteValidityTargets, "items": target},
			"since":       map[string]interface{}{"type": "string", "pattern": mcpNoteValidityDatePattern.String()},
		},
	}
}
