package product

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"compound/internal/candidates"
	"compound/internal/envelope"
	"compound/internal/eventstore"
)

const HypothesisDraftExpectedEffectPlaceholderPrefix = "OPERATOR MUST WRITE"

type HypothesisApproveInput struct {
	SettleApprovalID  string   `json:"settle_approval_id,omitempty"`
	Reason            string   `json:"reason,omitempty"`
	ResumeApprovalID  string   `json:"resume_approval_id,omitempty"`
	CandidateID       string   `json:"candidate_id"`
	ExpectedEffect    string   `json:"expected_effect"`
	Metrics           []string `json:"metrics"`
	ObservationWindow string   `json:"observation_window"`
	ReviewedBy        string   `json:"reviewed_by"`
}

type HypothesisApproveResult struct {
	Status       string
	Candidate    HypothesisCandidate
	ApprovalID   string
	TransitionID string
	SnapshotRef  string
}

var recordLoopTransition = RecordTransition

func HypothesisApprove(homePath string, in HypothesisApproveInput, now time.Time) (HypothesisApproveResult, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return HypothesisApproveResult{}, fmt.Errorf("COMPOUND_HOME required")
	}
	candidateID := strings.TrimSpace(in.CandidateID)
	if candidateID == "" {
		return HypothesisApproveResult{}, fmt.Errorf("candidate id required")
	}
	if in.SettleApprovalID != "" || in.Reason != "" {
		if strings.TrimSpace(in.SettleApprovalID) == "" || strings.TrimSpace(in.Reason) == "" || strings.TrimSpace(in.ReviewedBy) == "" {
			return HypothesisApproveResult{}, fmt.Errorf("settlement requires --settle-approval, --reason and --reviewed-by")
		}
		if in.ResumeApprovalID != "" || in.ExpectedEffect != "" || len(in.Metrics) != 0 || in.ObservationWindow != "" {
			return HypothesisApproveResult{}, fmt.Errorf("settlement cannot resume or change the original approval")
		}
	}
	if in.ResumeApprovalID != "" || in.SettleApprovalID != "" {
		return withHypothesisApprovalLock(homePath, candidateID, func() (HypothesisApproveResult, error) {
			return recoverHypothesisApproval(homePath, in, now)
		})
	}
	expectedEffect := strings.TrimSpace(in.ExpectedEffect)
	if expectedEffect == "" {
		return HypothesisApproveResult{}, fmt.Errorf("expected_effect required: the operator sentence is the hypothesis")
	}
	if strings.HasPrefix(expectedEffect, HypothesisDraftExpectedEffectPlaceholderPrefix) {
		return HypothesisApproveResult{}, fmt.Errorf("expected_effect is still the operator placeholder %q: write what the metric should do after the change, in your own words", HypothesisDraftExpectedEffectPlaceholderPrefix)
	}
	actor := strings.TrimSpace(in.ReviewedBy)
	if actor == "" {
		actor = "operator"
	}
	record, err := candidates.ReadRecord(homePath, candidates.ProductHypothesis, candidateID)
	if err != nil {
		return HypothesisApproveResult{}, err
	}
	var candidate HypothesisCandidate
	if err := json.Unmarshal(record.Body, &candidate); err != nil {
		return HypothesisApproveResult{}, fmt.Errorf("parse product hypothesis %q: %w", candidateID, err)
	}
	if pendingID, err := pendingHypothesisApproval(homePath, candidate); err != nil || pendingID != "" {
		if err == nil {
			err = fmt.Errorf("this candidate has an unsettled approval; do not mint another operation")
		}
		return approvalRecoveryRequired(HypothesisApproveResult{Candidate: candidate, ApprovalID: pendingID}, err)
	}
	if strings.TrimSpace(candidate.Verdict) != candidates.Park {
		return HypothesisApproveResult{}, fmt.Errorf("product hypothesis %s verdict is %q: only a parked hypothesis can be approved", candidateID, candidate.Verdict)
	}
	if result := strings.TrimSpace(candidate.Result); result != "" && result != "unknown" {
		return HypothesisApproveResult{}, fmt.Errorf("product hypothesis %s already has result %q: the loop is closed; approval is not the review door", candidateID, candidate.Result)
	}
	if strings.TrimSpace(candidate.ProductID) == "" {
		return HypothesisApproveResult{}, fmt.Errorf("product hypothesis %s is missing product_id: cannot receipt an approval on the product loop", candidateID)
	}
	approvalID := stableID("pha_", candidateID, expectedEffect, actor, now.UTC().Format(time.RFC3339Nano))
	return withHypothesisApprovalLock(homePath, candidateID, func() (HypothesisApproveResult, error) {
		return publishHypothesisApproval(homePath, record, candidate, in, actor, approvalID, now)
	})
}

func publishHypothesisApproval(homePath string, record candidates.Record, candidate HypothesisCandidate, in HypothesisApproveInput, actor, approvalID string, now time.Time) (HypothesisApproveResult, error) {
	candidateID := record.ID
	events, err := eventstore.Open(homePath)
	if err != nil {
		return HypothesisApproveResult{}, err
	}
	exists, err := events.Exists(stableID("tr_", approvalAbandonedKind, candidate.ProductID, approvalID))
	if err != nil {
		return HypothesisApproveResult{}, err
	}
	if exists {
		return HypothesisApproveResult{}, fmt.Errorf("approval %s was abandoned, result unknown", approvalID)
	}
	candidate = projectHypothesisApproval(candidate, in, actor, approvalID)
	snapshot, snapshotRef, err := freezeHypothesisApproval(homePath, record, candidate, in, actor, approvalID, now)
	if err != nil {
		return HypothesisApproveResult{}, err
	}
	intent, err := approvalSnapshotTransition(snapshot, snapshotRef, "product_hypothesis_approve_intent", "")
	if err != nil {
		return HypothesisApproveResult{}, err
	}
	if err := recordLoopTransition(homePath, intent); err != nil {
		return HypothesisApproveResult{}, err
	}
	result := HypothesisApproveResult{
		Candidate:  HypothesisCandidate{ID: candidate.ID, ProductID: candidate.ProductID},
		ApprovalID: approvalID, SnapshotRef: snapshotRef,
	}
	replaced, err := candidates.ReplaceCandidateIfCurrent(homePath, record, candidate)
	if err != nil {
		return approvalRecoveryRequired(result, err)
	}
	if !replaced.Replaced {
		refusal := fmt.Errorf("product hypothesis %s changed since the gate read (now %q): approval refused", candidateID, replaced.Current.Digest)
		outcome, err := approvalSnapshotTransition(snapshot, snapshotRef, "product_hypothesis_approve_refused", replaced.Current.Digest)
		if err == nil {
			err = recordLoopTransition(homePath, outcome)
		}
		if err != nil {
			return approvalRecoveryRequired(result, fmt.Errorf("%w; recording that refusal also failed: %v", refusal, err))
		}
		return HypothesisApproveResult{}, refusal
	}
	result.Candidate = candidate
	tr, err := approvalSnapshotTransition(snapshot, snapshotRef, "product_hypothesis_approve", "")
	if err != nil {
		return approvalRecoveryRequired(result, err)
	}
	if err := recordLoopTransition(homePath, tr); err != nil {
		return approvalRecoveryRequired(result, fmt.Errorf("approval committed but its outcome was not recorded: %w", err))
	}
	result.Status, result.TransitionID = "committed", tr.ID
	return result, nil
}

func withHypothesisApprovalLock(homePath, candidateID string, run func() (HypothesisApproveResult, error)) (result HypothesisApproveResult, err error) {
	release, err := lockProductOperation(homePath, stableID("product-hypothesis-approval-", candidateID))
	if err != nil {
		return result, err
	}
	defer func() {
		if unlockErr := release(); unlockErr != nil {
			err = errors.Join(err, unlockErr)
		}
	}()
	return run()
}

type approvalTransitionInput struct {
	Kind        string
	CandidateID string
	ApprovalID  string
	Actor       string
	Committed   bool
	Summary     string
}

func buildApprovalTransition(candidate HypothesisCandidate, in approvalTransitionInput, now time.Time) (envelope.Transition, error) {
	after := []string{"product_hypothesis:" + in.CandidateID}
	if in.Committed {
		after = append(after, "product_hypothesis_approve:"+in.ApprovalID)
	}
	return BuildLoopTransition(LoopTransitionInput{
		Kind:         in.Kind,
		ProductID:    candidate.ProductID,
		ObjectID:     in.ApprovalID,
		Actor:        in.Actor,
		SourceTrace:  "product_hypothesis_approve:" + in.CandidateID,
		BeforeRefs:   compact(append([]string{"product_hypothesis:" + in.CandidateID}, candidate.EvidenceRefs...)),
		AfterRefs:    compact(append(after, candidate.EvidenceRefs...)),
		EvidenceRefs: candidate.EvidenceRefs,
		Summary:      in.Summary,
	}, now)
}

func RunHypothesisApproveCLI(args []string, homePath string, stdout, stderr io.Writer, now time.Time) int {
	const usage = "usage: compound product hypothesis-approve <candidate_id> (--expected-effect <sentence> [--metrics m1,m2] [--window <span>] [--reviewed-by <actor>]|--resume-approval <id>|--settle-approval <id> --reason <text> --reviewed-by <actor>)"
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	in := HypothesisApproveInput{CandidateID: args[0]}
	flags := flag.NewFlagSet("hypothesis-approve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprintln(stderr, usage) }
	flags.StringVar(&in.ExpectedEffect, "expected-effect", "", "")
	flags.StringVar(&in.ResumeApprovalID, "resume-approval", "", "")
	flags.StringVar(&in.SettleApprovalID, "settle-approval", "", "")
	flags.StringVar(&in.Reason, "reason", "", "")
	flags.StringVar(&in.ReviewedBy, "reviewed-by", "", "")
	flags.StringVar(&in.ObservationWindow, "window", "", "")
	metrics := flags.String("metrics", "", "")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if flags.NArg() != 0 || (in.ExpectedEffect == "" && in.ResumeApprovalID == "" && in.SettleApprovalID == "") ||
		(slices.Contains(args[1:], "--settle-approval") && strings.TrimSpace(in.SettleApprovalID) == "") {
		flags.Usage()
		return 2
	}
	in.Metrics = compact(strings.Split(*metrics, ","))
	result, err := HypothesisApprove(homePath, in, now)
	if err != nil {
		fmt.Fprintln(stderr, "product hypothesis-approve:", err)
		return 1
	}
	fmt.Fprint(stdout, RenderHypothesisApprovalResult(result))
	return 0
}
