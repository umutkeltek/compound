package product

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"compound/internal/candidates"
	"compound/internal/envelope"
)

const pdlaw2ApprovalProduct = "product:law-fixture"

type pdlaw2ApprovalState struct {
	candidate string
	trail     []string
	frozen    []string
}

var pdlaw2FrozenRef = regexp.MustCompile(`artifact:sha256:[0-9a-f]+`)

type pdlaw2ApprovalRun struct {
	result HypothesisApproveResult
	err    error
}

func pdlaw2ApprovalKind(tr envelope.Transition) string {
	for _, kind := range []string{"product_hypothesis_approve_intent", "product_hypothesis_approve_refused", "product_hypothesis_approve"} {
		for _, ref := range tr.Projections.Product {
			if strings.HasPrefix(ref, kind+":") {
				return kind
			}
		}
	}
	return ""
}

func pdlaw2ApprovalIDOf(tr envelope.Transition, kind string) string {
	for _, ref := range tr.Projections.Product {
		if id, ok := strings.CutPrefix(ref, kind+":"); ok {
			return id
		}
	}
	return ""
}

func pdlaw2ReadApprovalState(t *testing.T, home, candidateID string) pdlaw2ApprovalState {
	t.Helper()
	record, err := candidates.ReadRecord(home, candidates.ProductHypothesis, candidateID)
	if err != nil {
		t.Fatal(err)
	}
	state := pdlaw2ApprovalState{candidate: string(record.Body)}
	if _, err := os.Stat(filepath.Join(home, "events")); errors.Is(err, os.ErrNotExist) {
		return state
	}
	for _, tr := range approvalTransitionTrail(t, home, candidateID) {
		body, err := json.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range pdlaw2FrozenRef.FindAllString(string(body), -1) {
			if !slices.Contains(state.frozen, ref) {
				state.frozen = append(state.frozen, ref)
			}
		}
		state.trail = append(state.trail, pdlaw2ApprovalKind(tr)+" "+pdlaw2FrozenRef.ReplaceAllString(string(body), "artifact:frozen"))
	}
	slices.Sort(state.trail)
	if len(state.frozen) > 1 {
		t.Fatalf("one approval's records cite %d frozen payloads %v; intent and outcome must cite the same one", len(state.frozen), state.frozen)
	}
	return state
}

func (s pdlaw2ApprovalState) kinds() []string {
	var out []string
	for _, line := range s.trail {
		out = append(out, strings.SplitN(line, " ", 2)[0])
	}
	return out
}

func (s pdlaw2ApprovalState) equal(o pdlaw2ApprovalState) bool {
	return s.candidate == o.candidate && slices.Equal(s.trail, o.trail)
}

func pdlaw2ApprovalInput(c *pdlawCase) HypothesisApproveInput {
	return HypothesisApproveInput{
		ExpectedEffect:    c.pick("Activation rises by five points.", "  Retention holds within two points.  ", "Signups double within a week."),
		Metrics:           pdlawPickOf(c, []string(nil), []string{"activation"}, []string{"activation", " retention ", ""}),
		ObservationWindow: c.pick("", "fourteen days", "  "),
		ReviewedBy:        c.pick("", "reviewer-a"),
	}
}

func pdlaw2Approve(c *pdlawCase, home, candidateID string, in HypothesisApproveInput, faultAt int, race *bool, label string) pdlaw2ApprovalRun {
	t := c.t
	t.Helper()
	calls := 0
	restore := swapRecordLoopTransition(func(h string, tr envelope.Transition) error {
		calls++
		kind := pdlaw2ApprovalKind(tr)
		current, err := loadHypothesisCandidate(h, candidateID)
		if err != nil {
			return err
		}
		recorded := pdlaw2ReadApprovalState(t, h, candidateID).kinds()
		witnessed := slices.Contains(current.CommittedApprovalIDs, pdlaw2ApprovalIDOf(tr, kind))
		switch kind {
		case "product_hypothesis_approve_intent":
			if witnessed || strings.TrimSpace(current.ExpectedEffect) == strings.TrimSpace(in.ExpectedEffect) {
				c.fatalf("%s: the approval wrote the candidate before its intent was recorded (candidate %+v)", label, current)
			}
		case "product_hypothesis_approve":
			if !slices.Contains(recorded, "product_hypothesis_approve_intent") {
				c.fatalf("%s: a committed outcome is being recorded with no intent on record (trail %v)", label, recorded)
			}
			if !witnessed || (in.ResumeApprovalID == "" && current.ExpectedEffect != strings.TrimSpace(in.ExpectedEffect)) {
				c.fatalf("%s: a committed outcome is being recorded while the candidate does not carry the approval (candidate %+v)", label, current)
			}
		case "product_hypothesis_approve_refused":
			if !slices.Contains(recorded, "product_hypothesis_approve_intent") {
				c.fatalf("%s: a refusal is being recorded with no intent on record (trail %v)", label, recorded)
			}
		default:
			c.fatalf("%s: the approval recorded a transition of unknown kind: %+v", label, tr.Projections.Product)
		}
		if calls == faultAt {
			return errors.New("injected recording failure")
		}
		if err := RecordTransition(h, tr); err != nil {
			return err
		}
		if kind == "product_hypothesis_approve_intent" && race != nil && *race {
			*race = false
			current.NextAction = "a concurrent writer moved the draft"
			if err := writeHypothesisCandidate(h, current); err != nil {
				return err
			}
		}
		return nil
	})
	defer restore()
	in.CandidateID = candidateID
	res, err := HypothesisApprove(home, in, tProduct)
	return pdlaw2ApprovalRun{result: res, err: err}
}

func pdlaw2CheckApprovalScenario(c *pdlawCase, in HypothesisApproveInput, faultAt int, race bool) {
	t := c.t
	label := "approval " + pdlawJSON(t, in) + " failing at recording " + []string{"none", "intent", "outcome"}[faultAt]
	if race {
		label += " with a concurrent writer after the intent"
	}
	refHome := t.TempDir()
	refID := mintHypothesisDraftFixture(t, refHome, pdlaw2ApprovalProduct, "synthetic onboarding change", []string{"activation"})
	refRace := race
	ref := pdlaw2Approve(c, refHome, refID, in, 0, &refRace, label+" (uninterrupted)")
	want := pdlaw2ReadApprovalState(t, refHome, refID)
	switch {
	case race && (ref.err == nil || !slices.Equal(want.kinds(), []string{"product_hypothesis_approve_intent", "product_hypothesis_approve_refused"})):
		c.fatalf("%s: an uninterrupted approval that lost the race must settle as refused; got err=%v trail %v", label, ref.err, want.kinds())
	case !race && (ref.err != nil || !slices.Equal(want.kinds(), []string{"product_hypothesis_approve", "product_hypothesis_approve_intent"})):
		c.fatalf("%s: an uninterrupted approval must settle as committed; got err=%v trail %v", label, ref.err, want.kinds())
	}

	home := t.TempDir()
	id := mintHypothesisDraftFixture(t, home, pdlaw2ApprovalProduct, "synthetic onboarding change", []string{"activation"})
	raceLeft := race
	run := pdlaw2Approve(c, home, id, in, faultAt, &raceLeft, label)
	if faultAt == 0 {
		if got := pdlaw2ReadApprovalState(t, home, id); !got.equal(want) {
			c.fatalf("%s: the same approval in two homes ended differently: %v and %v", label, got.kinds(), want.kinds())
		}
		return
	}
	if run.err == nil {
		c.fatalf("%s: an injected recording failure was reported as success %+v", label, run.result)
	}
	if run.result.Status == "recovery_required" && run.result.ApprovalID != "" {
		resume := HypothesisApproveInput{ResumeApprovalID: run.result.ApprovalID}
		first := pdlaw2Approve(c, home, id, resume, 0, nil, label+" resumed")
		once := pdlaw2ReadApprovalState(t, home, id)
		second := pdlaw2Approve(c, home, id, resume, 0, nil, label+" resumed twice")
		for _, recovered := range []pdlaw2ApprovalRun{first, second} {
			if (recovered.err == nil) != (ref.err == nil) || recovered.result.Status != ref.result.Status {
				c.fatalf("%s: resume reported status %q, err=%v; the uninterrupted approval reported %q, err=%v", label, recovered.result.Status, recovered.err, ref.result.Status, ref.err)
			}
		}
		if twice := pdlaw2ReadApprovalState(t, home, id); !twice.equal(once) {
			c.fatalf("%s: a second resume changed the state (%v -> %v, status %q -> %q)", label, once.kinds(), twice.kinds(), first.result.Status, second.result.Status)
		}
		if !once.equal(want) {
			c.fatalf("%s: the resume (status %q, err=%v) ended with trail %v and candidate %s; the uninterrupted run ended with trail %v and candidate %s", label, first.result.Status, first.err, once.kinds(), once.candidate, want.kinds(), want.candidate)
		}
		return
	}
	retry := pdlaw2Approve(c, home, id, in, 0, &raceLeft, label+" retried")
	if got := pdlaw2ReadApprovalState(t, home, id); !got.equal(want) || (retry.err == nil) != (ref.err == nil) {
		c.fatalf("%s: the failure (err=%v) offered no resume, and a retry (err=%v) ended with trail %v; the uninterrupted run ended with trail %v (err=%v)", label, run.err, retry.err, got.kinds(), want.kinds(), ref.err)
	}
}

func pdlaw2CheckApprovalGuard(c *pdlawCase, in HypothesisApproveInput, verdict, result string) {
	t := c.t
	home := t.TempDir()
	id := mintHypothesisDraftFixture(t, home, pdlaw2ApprovalProduct, "synthetic onboarding change", []string{"activation"})
	if verdict != "" || result != "" {
		candidate, err := loadHypothesisCandidate(home, id)
		if err != nil {
			t.Fatal(err)
		}
		if verdict != "" {
			candidate.Verdict = verdict
		}
		if result != "" {
			candidate.Result = result
		}
		if err := writeHypothesisCandidate(home, candidate); err != nil {
			t.Fatal(err)
		}
	}
	before := pdlawTreeDigest(t, home)
	run := pdlaw2Approve(c, home, id, in, 0, nil, "guarded approval")
	if run.err == nil {
		c.fatalf("approval %s of a draft with verdict %q result %q was accepted: %+v", pdlawJSON(t, in), verdict, result, run.result)
	}
	if diff := pdlawTreeDiff(before, pdlawTreeDigest(t, home)); len(diff) > 0 {
		c.fatalf("refused approval %s (verdict %q result %q, err=%v) changed stored bytes: %v", pdlawJSON(t, in), verdict, result, run.err, diff)
	}
}

func TestLaw_HypothesisApproval_IntentPrecedesWriteAndResumeEqualsUninterrupted(t *testing.T) {
	c := pdlawStart(t)
	for _, sentence := range []string{"", "   ", HypothesisDraftExpectedEffectPlaceholderPrefix, "  " + HypothesisDraftExpectedEffectPlaceholderPrefix + ": what should activation do?"} {
		pdlaw2CheckApprovalGuard(c, HypothesisApproveInput{ExpectedEffect: sentence}, "", "")
	}
	pdlaw2CheckApprovalGuard(c, HypothesisApproveInput{ExpectedEffect: "Activation rises by five points."}, candidates.Operationalize, "")
	pdlaw2CheckApprovalGuard(c, HypothesisApproveInput{ExpectedEffect: "Activation rises by five points."}, "", "supported")
	for i := 0; i < c.iterations(1); i++ {
		for _, race := range []bool{false, true} {
			for faultAt := 0; faultAt <= 2; faultAt++ {
				if race && faultAt == 2 {
					continue
				}
				pdlaw2CheckApprovalScenario(c, pdlaw2ApprovalInput(c), faultAt, race)
			}
		}
	}
}
