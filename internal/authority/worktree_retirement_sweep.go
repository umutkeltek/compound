package authority

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/envelope"
	"compound/internal/policy"
	"compound/internal/reviewartifact"
	"compound/internal/work"
)

const (
	WorktreeRetirementSweepSchemaVersion = "compound.worktree_retirement_sweep.v0.1"
	WorktreeRetirementSweepDefaultMinAge = 14 * 24 * time.Hour

	WorktreeRetirementSweepRemoved        = "removed"
	WorktreeRetirementSweepKept           = "kept"
	WorktreeRetirementSweepWaiting        = "waiting"
	WorktreeRetirementSweepAlreadyRemoved = "already_removed"
)

type WorktreeRetirementSweepRequest struct {
	HomePath string
	Actor    string
	WorkID   string
	MinAge   time.Duration
}

type WorktreeRetirementSweepDependencies struct {
	Git           WorktreeRetirementGit
	Evaluate      func(action envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error)
	RecordOutcome func(outcome WorktreeRetirementActionOutcome, now time.Time) (WorktreeRetirementActionProof, error)
}

type WorktreeRetirementSweepEntry struct {
	PlanID         string `json:"plan_id"`
	QuarantinePath string `json:"quarantine_path,omitempty"`
	Outcome        string `json:"outcome"`
	Reason         string `json:"reason,omitempty"`
	ActionIntentID string `json:"action_intent_id,omitempty"`
	ReceiptID      string `json:"receipt_id,omitempty"`
}

type WorktreeRetirementSweepReport struct {
	SchemaVersion string                         `json:"schema_version"`
	MinAge        string                         `json:"min_age"`
	Removed       int                            `json:"removed"`
	Kept          int                            `json:"kept"`
	Waiting       int                            `json:"waiting"`
	Entries       []WorktreeRetirementSweepEntry `json:"entries"`
}

type worktreeRetirementSweepRecord struct {
	SchemaVersion    string `json:"schema_version"`
	PlanID           string `json:"plan_id"`
	ResultID         string `json:"result_id"`
	QuarantinePath   string `json:"quarantine_path"`
	Outcome          string `json:"outcome"`
	ActionIntentID   string `json:"action_intent_id"`
	PolicyDecisionID string `json:"policy_decision_id"`
	ReceiptID        string `json:"receipt_id"`
	SweptAt          string `json:"swept_at"`
}

func ParseWorktreeRetirementSweepAge(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("--min-age %q is not a number of days", value)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	age, err := time.ParseDuration(value)
	if err != nil || age < 0 {
		return 0, fmt.Errorf("--min-age %q is not a duration such as 14d or 36h", value)
	}
	return age, nil
}

func SweepWorktreeRetirementQuarantinesFromArgs(ctx context.Context, homePath string, args []string, git WorktreeRetirementGit, now time.Time) (WorktreeRetirementSweepReport, error) {
	flags := flag.NewFlagSet("worktree-retire sweep", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	workID := flags.String("work", "", "")
	actor := flags.String("actor", "", "")
	minAge := flags.String("min-age", "14d", "")
	flags.Bool("json", true, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || strings.TrimSpace(*workID) == "" || strings.TrimSpace(*actor) == "" {
		return WorktreeRetirementSweepReport{}, fmt.Errorf("usage: sweep --work WORK --actor LEASE_HOLDER [--min-age 14d]")
	}
	age, err := ParseWorktreeRetirementSweepAge(*minAge)
	if err != nil {
		return WorktreeRetirementSweepReport{}, err
	}
	store, err := work.Open(homePath)
	if err != nil {
		return WorktreeRetirementSweepReport{}, err
	}
	if err := verifyWorktreeRetirementSweepLease(store, *workID, *actor); err != nil {
		return WorktreeRetirementSweepReport{}, err
	}
	cfg, _, err := policy.LoadConfig(homePath)
	if err != nil {
		return WorktreeRetirementSweepReport{}, err
	}
	return SweepWorktreeRetirementQuarantines(ctx, WorktreeRetirementSweepRequest{HomePath: homePath, Actor: *actor, WorkID: *workID, MinAge: age}, WorktreeRetirementSweepDependencies{
		Git: git,
		Evaluate: func(action envelope.ActionIntent, at time.Time) (envelope.PolicyDecision, error) {
			return policy.Evaluate(action, cfg, at), nil
		},
		RecordOutcome: func(outcome WorktreeRetirementActionOutcome, at time.Time) (WorktreeRetirementActionProof, error) {
			recorded, err := store.RecordReceiptedAction(*workID, work.ReceiptedActionInput{
				Action: outcome.Action, PreEvaluatedDecision: &outcome.Decision, ExpectedWorkState: "running",
				Outcome: outcome.Outcome, Changed: outcome.Changed, Summary: outcome.Summary,
				MoveType: "control_plane_repair", ProofRefs: outcome.ProofRefs,
				BeforeRefs: outcome.BeforeRefs, AfterRefs: outcome.AfterRefs, FailureCause: outcome.FailureCause,
			}, at)
			if err != nil {
				return WorktreeRetirementActionProof{}, err
			}
			return WorktreeRetirementActionProof{
				ActionIntentID: recorded.Action.ID, PolicyDecisionID: recorded.Decision.ID,
				ReceiptID: recorded.Receipt.ID, TransitionID: recorded.Transition.ID,
			}, nil
		},
	}, now)
}

func verifyWorktreeRetirementSweepLease(store *work.Store, workID, actor string) error {
	w, err := store.Get(strings.TrimSpace(workID))
	if err != nil {
		return err
	}
	if w.State != "running" {
		return fmt.Errorf("sweep work %s must be running, got %s", w.ID, w.State)
	}
	leases, err := store.ListLeases()
	if err != nil {
		return err
	}
	for _, lease := range leases {
		if lease.WorkID == w.ID && lease.By == strings.TrimSpace(actor) {
			return nil
		}
	}
	return fmt.Errorf("sweep actor %s does not hold the lease of work %s", actor, w.ID)
}

func SweepWorktreeRetirementQuarantines(ctx context.Context, req WorktreeRetirementSweepRequest, deps WorktreeRetirementSweepDependencies, now time.Time) (WorktreeRetirementSweepReport, error) {
	report := WorktreeRetirementSweepReport{SchemaVersion: WorktreeRetirementSweepSchemaVersion, MinAge: req.MinAge.String(), Entries: []WorktreeRetirementSweepEntry{}}
	if deps.Git == nil {
		deps.Git = ExecWorktreeRetirementGit{}
	}
	if deps.Evaluate == nil || deps.RecordOutcome == nil {
		return report, fmt.Errorf("worktree retirement sweep needs a policy evaluator and an outcome recorder")
	}
	if strings.TrimSpace(req.Actor) == "" || strings.TrimSpace(req.WorkID) == "" {
		return report, fmt.Errorf("worktree retirement sweep needs --actor and --work")
	}
	if now.IsZero() {
		now = time.Now()
	}
	resultPaths, err := worktreeRetirementSweepResultPaths(req.HomePath)
	if err != nil {
		return report, err
	}
	var failures []error
	for _, resultPath := range resultPaths {
		entry, err := sweepWorktreeRetirementQuarantine(ctx, req, deps, resultPath, now)
		if entry.PlanID == "" {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", entry.PlanID, err))
		}
		switch entry.Outcome {
		case WorktreeRetirementSweepRemoved:
			report.Removed++
		case WorktreeRetirementSweepKept:
			report.Kept++
		case WorktreeRetirementSweepWaiting:
			report.Waiting++
		}
		report.Entries = append(report.Entries, entry)
	}
	return report, errors.Join(failures...)
}

func worktreeRetirementSweepResultPaths(homePath string) ([]string, error) {
	current, err := reviewartifact.Dir(homePath, WorktreeRetirementReviewArea)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, dir := range []string{current, filepath.Join(homePath, "reviews", SourceControlCleanupReviewArea)} {
		matches, err := filepath.Glob(filepath.Join(dir, "*.retirement.result.json"))
		if err != nil {
			return nil, err
		}
		paths = append(paths, matches...)
	}
	sort.Strings(paths)
	return paths, nil
}

func sweepWorktreeRetirementQuarantine(ctx context.Context, req WorktreeRetirementSweepRequest, deps WorktreeRetirementSweepDependencies, resultPath string, now time.Time) (WorktreeRetirementSweepEntry, error) {
	result, err := loadWorktreeRetirementResult(resultPath)
	if err != nil || result.CheckoutState != gitrepository.WorktreeRetirementCheckoutQuarantined {
		return WorktreeRetirementSweepEntry{}, nil
	}
	entry := WorktreeRetirementSweepEntry{PlanID: result.PlanID, QuarantinePath: result.QuarantinePath, Outcome: WorktreeRetirementSweepKept}
	keep := func(reason string) (WorktreeRetirementSweepEntry, error) {
		entry.Reason = reason
		return entry, nil
	}
	dir := filepath.Dir(resultPath)
	recordPath := filepath.Join(dir, result.PlanID+".retirement.sweep.json")
	if _, err := os.Stat(recordPath); err == nil {
		entry.Outcome = WorktreeRetirementSweepAlreadyRemoved
		return entry, nil
	}
	if result.ResultDigest != worktreeRetirementResultDigest(result) || result.Status != "completed" || result.QuarantinePath == "" || result.QuarantineSnapshot == nil {
		return keep("retirement result is not an intact completed quarantine record")
	}
	plan, err := LoadWorktreeRetirementPlan(filepath.Join(dir, result.PlanID+".retirement.json"))
	if err != nil || plan.ID != result.PlanID || plan.PlanDigest != result.PlanDigest || plan.Worktree == nil {
		return keep("retirement plan is missing or does not match the result")
	}
	takenAt, err := time.Parse(time.RFC3339Nano, result.QuarantineSnapshot.TakenAt)
	if err != nil {
		return keep("quarantine snapshot time is unreadable")
	}
	if now.Sub(takenAt) < req.MinAge {
		entry.Outcome, entry.Reason = WorktreeRetirementSweepWaiting, "quarantined "+takenAt.UTC().Format(time.RFC3339)+", younger than "+req.MinAge.String()
		return entry, nil
	}
	quarantine := result.QuarantinePath
	if _, candidates, err := retirementQuarantineCandidates(ctx, deps.Git, plan); err != nil || !containsRetirementPath(candidates, quarantine) {
		return keep("quarantine path is not this plan's quarantine")
	}
	if info, err := os.Lstat(quarantine); err != nil || !info.IsDir() {
		return keep("quarantined checkout is missing or not a directory")
	}
	if err := verifyRetirementQuarantineRegistered(ctx, deps.Git, plan.RepoRoot, quarantine); err != nil {
		return keep(err.Error())
	}
	paths, err := gitrepository.RetirementRecoveryStorePaths(plan, result.RecoveryStoreRefs)
	if err != nil || len(paths) == 0 {
		return keep("sealed recovery copies are not recorded")
	}
	stored := plan
	stored.RecoveryProofs = nil
	for digest, path := range paths {
		stored.RecoveryProofs = append(stored.RecoveryProofs, WorktreeRetirementRecoveryProof{Kind: "sha256-file", Digest: digest, Path: path, Reference: "sha256-file:" + strings.TrimPrefix(digest, "sha256:") + ":" + path})
	}
	if err := verifyRetirementStoredCopies(ctx, stored); err != nil {
		return keep("seal missing: " + err.Error())
	}
	if err := retirementQuarantineHolders(ctx, quarantine); err != nil {
		return keep(err.Error())
	}
	fresh, _, err := takeRetirementQuarantineSnapshot(ctx, deps.Git, quarantine, now)
	if err != nil {
		return keep(err.Error())
	}
	if changed := retirementSnapshotDifferences(*result.QuarantineSnapshot, fresh); len(changed) > 0 {
		return keep("changed since quarantine: " + strings.Join(changed, ", "))
	}
	action := newWorktreeRetirementSweepAction(req, plan, result, now)
	decision, err := deps.Evaluate(action, now)
	if err == nil {
		err = action.Validate()
	}
	if err == nil {
		err = decision.Validate()
	}
	if err != nil || decision.ActionIntentID != action.ID || !policy.Allowed(decision) {
		return keep("policy does not allow the removal")
	}
	entry.ActionIntentID = action.ID
	_, removeErr := deps.Git.Run(ctx, plan.RepoRoot, "worktree", "remove", quarantine)
	outcome := WorktreeRetirementActionOutcome{
		Action: action, Decision: decision, Outcome: "completed", Changed: true,
		Summary:    "removed a quarantined checkout that stayed unchanged for " + req.MinAge.String(),
		ProofRefs:  []string{"worktree-retirement-result:" + result.ID, "worktree-quarantine:" + quarantine},
		BeforeRefs: []string{"worktree-quarantine:" + quarantine + "@" + fresh.Head},
		AfterRefs:  []string{"worktree-retirement-sweep:" + result.PlanID},
	}
	if removeErr != nil {
		_, statErr := os.Lstat(quarantine)
		outcome.Outcome, outcome.Changed = "failed", statErr == nil
		outcome.Summary = "quarantined checkout removal failed; what is left stays in quarantine: " + removeErr.Error()
		outcome.FailureCause = &envelope.FailureCause{SurfaceOutcome: "failed", Mechanism: "git worktree remove"}
	}
	proof, recordErr := deps.RecordOutcome(outcome, now)
	if removeErr != nil {
		entry.Reason = "remove failed; the rest stays in quarantine: " + removeErr.Error()
		return entry, recordErr
	}
	if filepath.Base(filepath.Dir(quarantine)) == "compound-retirement-quarantine" {
		_ = os.Remove(filepath.Dir(quarantine))
	}
	entry.Outcome = WorktreeRetirementSweepRemoved
	if recordErr != nil {
		return entry, fmt.Errorf("removed %s but could not record the receipt: %w", quarantine, recordErr)
	}
	entry.ReceiptID = proof.ReceiptID
	record := worktreeRetirementSweepRecord{
		SchemaVersion: WorktreeRetirementSweepSchemaVersion, PlanID: result.PlanID, ResultID: result.ID,
		QuarantinePath: quarantine, Outcome: WorktreeRetirementSweepRemoved, ActionIntentID: proof.ActionIntentID,
		PolicyDecisionID: proof.PolicyDecisionID, ReceiptID: proof.ReceiptID, SweptAt: now.UTC().Format(time.RFC3339Nano),
	}
	return entry, writeRetirementDurableJSON(recordPath, record)
}

func containsRetirementPath(paths []string, want string) bool {
	for _, path := range paths {
		if sameRetirementPath(path, want) {
			return true
		}
	}
	return false
}

func verifyRetirementQuarantineRegistered(ctx context.Context, git WorktreeRetirementGit, repo, quarantine string) error {
	out, err := git.Run(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return fmt.Errorf("list worktrees: %w", err)
	}
	records, err := parseRetirementWorktrees(out)
	if err != nil {
		return err
	}
	for _, record := range records {
		if sameRetirementPath(record.Path, quarantine) {
			if record.Locked {
				return fmt.Errorf("quarantined checkout is locked")
			}
			return nil
		}
	}
	return fmt.Errorf("quarantined checkout is no longer registered with Git")
}

func newWorktreeRetirementSweepAction(req WorktreeRetirementSweepRequest, plan WorktreeRetirementPlan, result WorktreeRetirementResult, now time.Time) envelope.ActionIntent {
	snapshot := *result.QuarantineSnapshot
	id := "act_" + digestRetirementHex([]byte(plan.ID + "|sweep|" + result.QuarantinePath + "|" + snapshot.TakenAt + "|" + req.Actor + "|" + now.UTC().Format(time.RFC3339Nano)))[:12]
	return envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent, ID: id, CreatedAt: now.UTC().Format(time.RFC3339Nano),
			Producer: envelope.Producer{Kind: "cli", Name: "compound"}, IDs: envelope.IDs{WorkID: req.WorkID},
			Authority: envelope.Authority{SourceClass: "runtime", Status: "current"}, Privacy: "private", Risk: "tier1",
			EvidenceRefs: []string{"worktree-retirement-result:" + result.ID, "worktree-quarantine:" + result.QuarantinePath},
			Uncertainty:  envelope.Uncertainty{Level: "known"},
		},
		Actor: req.Actor, Capability: "source-control.worktree-retire", Action: "sweep_quarantined_worktree",
		Target:        envelope.ActionTarget{Kind: "git-repository", ID: plan.ID, Path: plan.RepoRoot},
		MutationClass: "local_reversible", Reversibility: "easy", BlastRadius: "repo",
		Preview:      "remove the quarantined checkout " + result.QuarantinePath + ", unchanged since its snapshot",
		RollbackPlan: "add a new worktree at the sealed commit " + snapshot.Head + " from the immutable recovery bundle; ignored build output is not kept",
	}
}
