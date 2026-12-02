package mem

// lesson_hooks.go — the lesson's edges to its consumers: the hook-index line in
// the skill file, the `work close --used` supersede step, and the status filter
// importers use so status never promotes. See lesson.go for the ruling.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"compound/internal/envelope"
)

// LessonTriggerLine is the hook-index record for a lesson with a trigger:
// `trigger: {"id":…,"tool":…,"pattern":…,"how_to_apply":…,"source":…}`. The
// tool-call hook reads these lines from skill files. A harness delivers hook
// context with the NEXT tool result, so a trigger should match the step before
// the damage (the listing or dry-run call), not only the destructive one.
type LessonTriggerLine struct {
	ID         string `json:"id"`
	Tool       string `json:"tool"`
	Pattern    string `json:"pattern"`
	HowToApply string `json:"how_to_apply"`
	Source     string `json:"source"`
}

// LessonSkillLines renders what the lesson door appends to the skill's
// "## Lessons" section: the dated why/how line, plus a `trigger: {JSON}` line
// when the lesson carries a trigger.
func LessonSkillLines(claim Claim) []string {
	lines := []string{LessonSkillLine(claim)}
	trigger, ok, err := ParseLessonTrigger(claim.Qualifiers["trigger"])
	if err != nil || !ok {
		return lines
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(LessonTriggerLine{ID: claim.ID, Tool: trigger.Tool, Pattern: trigger.Pattern, HowToApply: claim.Object, Source: "lesson:" + claim.ID}); err != nil {
		return lines
	}
	return append(lines, "trigger: "+strings.TrimSpace(buf.String()))
}

// RecordLessonUses is the `work close --used` hook-up: every used ref naming a
// lesson claim (claim_* or lesson:claim_*) resolves its contradiction in favour
// of the used lesson. Close has already succeeded, so failures are warnings.
// It returns the lessons it superseded, so the caller can rebuild the hook
// index (hook.RecordLessonUses does).
func RecordLessonUses(homePath, workID, actor, usedCSV string, stdout, stderr io.Writer) []string {
	var refs []string
	for _, ref := range strings.Split(usedCSV, ",") {
		if ref = strings.TrimPrefix(strings.TrimSpace(ref), "lesson:"); strings.HasPrefix(ref, "claim_") {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	store, err := Open(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "warning: lesson use not recorded:", err)
		return nil
	}
	var superseded []string
	for _, ref := range refs {
		res, err := store.ResolveContestedLessonOnUse(ref, actor, workID, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "warning: lesson use %s not recorded: %v\n", ref, err)
		} else if len(res.Superseded) > 0 {
			fmt.Fprintf(stdout, "lesson %s used: superseded contested %s\n", ref, strings.Join(res.Superseded, ","))
			superseded = append(superseded, res.Superseded...)
		}
	}
	return superseded
}

func LessonMissHow(sig envelope.SurpriseSignal) string {
	return lessonMissLine(sig) + " Drop the previous how."
}

func lessonMissLine(sig envelope.SurpriseSignal) string {
	pred := sig.PredictedOutcome
	if sig.PredictedMoveType != "" {
		pred += "/" + sig.PredictedMoveType
	}
	act := sig.ActualOutcome
	if sig.ActualMoveType != "" {
		act += "/" + sig.ActualMoveType
	}
	return "Stake missed: predicted " + pred + " but closed " + act + "."
}

func (s *Store) CorrectLessonOnMiss(claimID, actor, workID, receiptID string, sig envelope.SurpriseSignal, now time.Time) (LessonResult, []string, error) {
	var zero LessonResult
	if !sig.Diverged {
		return zero, nil, nil
	}
	claimID = strings.TrimPrefix(strings.TrimSpace(claimID), "lesson:")
	claims, err := s.loadClaimsRaw()
	if err != nil {
		return zero, nil, err
	}
	var used Claim
	found := false
	for _, c := range claims {
		if c.ID == claimID {
			used = c
			found = true
			break
		}
	}
	if !found || used.ClaimType != ClaimTypeLesson || lessonRetired(used) {
		return zero, nil, nil
	}
	maxSeq, err := s.maxLedgerSeq()
	if err != nil {
		return zero, nil, err
	}
	gone, err := s.supersededAsOf(maxSeq)
	if err != nil {
		return zero, nil, err
	}
	if gone[used.ID] {
		return zero, nil, nil
	}
	res, err := s.WriteLesson(LessonInput{
		Why:               "the staked close missed",
		How:               LessonMissHow(sig),
		Skill:             used.Qualifiers["skill"],
		Trigger:           used.Qualifiers["trigger"],
		AllowBroadTrigger: used.Qualifiers[LessonBroadTriggerQualifier] == "allowed",
		Evidence:          []string{"work:" + workID, "receipt:" + receiptID},
		Slot:              used.Entity + "::" + used.Predicate,
		Actor:             actor,
		Harness:           used.ProvenanceLane,
		WorkID:            workID,
	}, now)
	if err != nil {
		return zero, nil, err
	}
	use, err := s.ResolveContestedLessonOnUse(res.Claim.ID, actor, workID, now)
	if err != nil {
		return res, nil, err
	}
	return res, use.Superseded, nil
}

const (
	LessonMissCauseLesson  = "lesson"
	LessonMissCauseOutside = "outside"
)

func ParseLessonMissCause(raw string) (kind, detail string, err error) {
	kind, detail, _ = strings.Cut(strings.TrimSpace(raw), ":")
	kind, detail = strings.TrimSpace(kind), oneLine(detail)
	switch kind {
	case "", LessonMissCauseLesson, LessonMissCauseOutside:
		return kind, detail, nil
	}
	return "", "", fmt.Errorf("--miss-cause must be %q or %q (optionally %q); got %q", LessonMissCauseLesson, LessonMissCauseOutside, "outside:<what>", raw)
}

func lessonRefs(usedCSV string) []string {
	var refs []string
	for _, ref := range strings.Split(usedCSV, ",") {
		if ref = strings.TrimPrefix(strings.TrimSpace(ref), "lesson:"); strings.HasPrefix(ref, "claim_") {
			refs = append(refs, ref)
		}
	}
	return refs
}

func CorrectUsedLessonsOnMiss(homePath, workID, receiptID, actor, usedCSV, cause string, sig envelope.SurpriseSignal, stdout, stderr io.Writer) []string {
	refs := lessonRefs(usedCSV)
	if !sig.Diverged || len(refs) == 0 {
		return nil
	}
	kind, detail, err := ParseLessonMissCause(cause)
	if err != nil {
		fmt.Fprintln(stderr, "warning: missed lesson not handled:", err)
		return nil
	}
	if kind == LessonMissCauseOutside {
		for _, ref := range refs {
			fmt.Fprintf(stdout, "lesson %s untouched: the missed stake has an outside cause (%s)\n", ref, orDef(detail, "not named"))
		}
		return nil
	}
	store, err := Open(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "warning: missed lesson not handled:", err)
		return nil
	}
	now := time.Now()
	var superseded []string
	for _, ref := range refs {
		if kind == LessonMissCauseLesson {
			res, gone, err := store.CorrectLessonOnMiss(ref, actor, workID, receiptID, sig, now)
			if err != nil {
				fmt.Fprintf(stderr, "warning: lesson %s not corrected after a missed stake: %v\n", ref, err)
				continue
			}
			if res.Outcome == LessonOutcomePromoted || res.Outcome == LessonOutcomeContested {
				fmt.Fprintf(stdout, "lesson %s missed its stake and was blamed for it: replaced by %s\n", ref, res.Claim.ID)
			}
			superseded = append(superseded, gone...)
			continue
		}
		res, err := store.DemoteLesson(LessonChangeInput{ID: ref, Actor: actor, WorkID: workID,
			Reason:   lessonMissLine(sig) + " Work " + workID + ", " + now.UTC().Format("2006-01-02") + ".",
			Evidence: []string{"work:" + workID, "receipt:" + receiptID}}, now)
		if err != nil {
			fmt.Fprintf(stderr, "warning: lesson %s not demoted after a missed stake: %v\n", ref, err)
			continue
		}
		fmt.Fprintf(stdout, "lesson %s demoted after a missed stake: served as evidence only until a held stake or a reviewer restores it (%s)\n", ref, res.Claim.ID)
		superseded = append(superseded, res.Prior.ID)
	}
	return superseded
}

func RestoreDemotedLessonsOnHit(homePath, workID, actor, usedCSV string, stdout, stderr io.Writer) []string {
	refs := lessonRefs(usedCSV)
	if len(refs) == 0 {
		return nil
	}
	store, err := Open(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "warning: demoted lesson not restored:", err)
		return nil
	}
	claims, err := store.loadClaimsRaw()
	if err != nil {
		fmt.Fprintln(stderr, "warning: demoted lesson not restored:", err)
		return nil
	}
	demoted := map[string]bool{}
	for _, c := range claims {
		if c.ClaimType == ClaimTypeLesson && lessonDemoted(c) {
			demoted[c.ID] = true
		}
	}
	var restored []string
	for _, ref := range refs {
		if !demoted[ref] {
			continue
		}
		res, err := store.RestoreLesson(LessonChangeInput{ID: ref, Actor: actor, WorkID: workID, Reason: "staked close held on work " + workID}, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "warning: demoted lesson %s not restored: %v\n", ref, err)
			continue
		}
		fmt.Fprintf(stdout, "lesson %s restored: a staked close that used it held (%s)\n", ref, res.Claim.ID)
		restored = append(restored, res.Prior.ID)
	}
	return restored
}

// WithoutStatusRows drops status-typed candidates (status never promotes) and
// reports how many it dropped, for importers that would otherwise promote them.
func WithoutStatusRows(in []Candidate) ([]Candidate, int) {
	out := make([]Candidate, 0, len(in))
	for _, c := range in {
		if StatusNeverPromotes(c.ID, c.ClaimType) == nil {
			out = append(out, c)
		}
	}
	return out, len(in) - len(out)
}
