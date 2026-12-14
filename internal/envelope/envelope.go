package envelope

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	SVEffectiveContractV01 = "compound.effective_contract.v0.1"
	SVEffectiveContract    = "compound.effective_contract.v0.2"
	SVContextRequest       = "compound.context_request.v0.1"
	SVContextPack          = "compound.context_pack.v0.1"
	SVWork                 = "compound.work.v0.1"
	SVSourceEnvelope       = "compound.source_envelope.v0.1"
	SVActionIntent         = "compound.action_intent.v0.1"
	SVPolicyDecision       = "compound.policy_decision.v0.1"
	SVHookEvent            = "compound.hook_event.v0.1"
	SVTraceEnvelope        = "compound.trace_envelope.v0.1"
	SVReceipt              = "compound.receipt.v0.1"
	SVTransition           = "compound.transition.v0.1"
)

var (
	Privacies                = []string{"public", "private", "sensitive", "secret"}
	Risks                    = []string{"tier0", "tier1", "tier2", "tier3"}
	SourceClasses            = []string{"source", "generated", "evidence", "review", "runtime", "private_overlay"}
	AuthorityStatuses        = []string{"current", "stale", "disputed", "superseded", "unknown"}
	UncertaintyLevels        = []string{"known", "inferred", "suspected", "unknown"}
	WorkStates               = []string{"proposed", "admitted", "ready", "claimed", "running", "verifying", "completed", "held", "blocked", "failed", "cancelled"}
	MutationClasses          = []string{"read", "local_reversible", "external_side_effect", "public", "destructive", "financial", "security"}
	Reversibilities          = []string{"none", "easy", "manual", "hard", "irreversible"}
	PolicyOutcomes           = []string{"allow", "allow_with_obligations", "hold", "deny"}
	MoveTypes                = []string{"outward_delta", "memory_delta", "rule_delta", "control_plane_repair", "audit_only"}
	DeltaCauses              = []string{"repair", "retire", "accept", "invalidate"}
	BranchKinds              = []string{"opens", "blocks", "supersedes", "validates", "retires", "routes_to"}
	ProofMedia               = []string{"web-ui", "ios", "cli", "api", "none"}
	ProjectionKinds          = []string{"memory", "skill", "product", "cost", "risk", "taste", "routing", "human_attention", "rule", "control_plane"}
	ProjectionRoles          = []string{"offered", "used", "missed", "false_triggered", "validated", "candidate", "promoted", "parked", "rejected", "proof"}
	HookNames                = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "SessionEnd", "Stop"}
	HookStatuses             = []string{"ok", "fail_open", "blocked", "error"}
	FailOpenReasons          = []string{FailOpenCapabilityAbsent, FailOpenContextUnavailable, FailOpenBudgetExceeded}
	ReceiptOutcomes          = []string{"completed", "blocked", "failed", "no_op"}
	RequestedModes           = []string{"observe", "plan", "execute", "review"}
	RouteDeviationRiskGrades = []string{RouteDeviationGate, RouteDeviationJudge, RouteDeviationTidy}
	PlanClasses              = []string{"oneshot", "plan_doc", "phased"}
	ProposalKinds            = []string{ProposalKindOrdinary, ProposalKindHarnessEdit}
)

const (
	RouteDeviationGate      = "gate"
	RouteDeviationJudge     = "judge"
	RouteDeviationTidy      = "tidy"
	ProposalKindOrdinary    = "ordinary"
	ProposalKindHarnessEdit = "harness_edit"
)

const (
	RetrievalLevelNotAttempted = "not_attempted"
	RetrievalLevelUsed         = "used"
	RetrievalLevelDegraded     = "degraded"
	RetrievalLevelRefused      = "refused"

	RetrievalErrorUnavailable      = "unavailable"
	RetrievalErrorUnsupported      = "unsupported"
	RetrievalErrorEmbedderMismatch = "embedder_mismatch"
	RetrievalErrorProtocolVersion  = "protocol_version"
	RetrievalErrorEngineAhead      = "engine_ahead"
	RetrievalErrorUnownedClaim     = "unowned_claim"
	RetrievalErrorRetrieval        = "retrieval_error"

	RetrievalFallbackLedgerRanker    = "ledger_ranker"
	RetrievalAuthorityCompoundLedger = "compound_ledger"
)

var (
	retrievalLevels = []string{
		RetrievalLevelNotAttempted,
		RetrievalLevelUsed,
		RetrievalLevelDegraded,
		RetrievalLevelRefused,
	}
	retrievalDegradedErrorClasses = []string{
		RetrievalErrorUnavailable,
		RetrievalErrorUnsupported,
		RetrievalErrorRetrieval,
	}
	retrievalRefusedErrorClasses = []string{
		RetrievalErrorEmbedderMismatch,
		RetrievalErrorProtocolVersion,
		RetrievalErrorEngineAhead,
		RetrievalErrorUnownedClaim,
	}
)

var nextConsumerRe = regexp.MustCompile(`^[a-z][a-z0-9_.:/-]{0,63}$`)

var retrievalEngineIdentityRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

var capabilitySkillRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

var branchSlugRe = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

var capabilityClassRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

func ValidCapabilityClassSlug(s string) bool { return capabilityClassRe.MatchString(s) }

func oneOf(val string, set []string) bool {
	for _, s := range set {
		if val == s {
			return true
		}
	}
	return false
}

type verr struct{ errs []string }

func (v *verr) addf(f string, a ...any) { v.errs = append(v.errs, fmt.Sprintf(f, a...)) }
func (v *verr) req(field, val string) {
	if strings.TrimSpace(val) == "" {
		v.addf("%s is required", field)
	}
}
func (v *verr) enum(field, val string, s []string, required bool) {
	if val == "" {
		if required {
			v.addf("%s is required", field)
		}
		return
	}
	if !oneOf(val, s) {
		v.addf("%s=%q not one of %v", field, val, s)
	}
}
func (v *verr) result(kind string) error {
	if len(v.errs) == 0 {
		return nil
	}
	return fmt.Errorf("%s invalid: %s", kind, strings.Join(v.errs, "; "))
}

type Producer struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Version string `json:"version"`
	LaneID  string `json:"lane_id,omitempty"`
}
type IDs struct {
	WorkID        string `json:"work_id,omitempty"`
	RunID         string `json:"run_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	TransitionID  string `json:"transition_id,omitempty"`
	ContextPackID string `json:"context_pack_id,omitempty"`
	ContractID    string `json:"contract_id,omitempty"`
}
type Scope struct {
	EntityID  string `json:"entity_id,omitempty"`
	ProjectID string `json:"project_id,omitempty"`
	ProductID string `json:"product_id,omitempty"`
	Surface   string `json:"surface,omitempty"`
}
type Authority struct {
	SourceClass    string `json:"source_class"`
	Owner          string `json:"owner,omitempty"`
	SourceRevision string `json:"source_revision,omitempty"`
	Status         string `json:"status,omitempty"`
}
type Uncertainty struct {
	Level  string `json:"level"`
	Reason string `json:"reason,omitempty"`
}

type HostBindings struct {
	HostID   string `json:"host_id,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
}

func (h HostBindings) Validate() error {
	if err := validateHostIDField("host_bindings.host_id", h.HostID); err != nil {
		return err
	}
	if err := validateHostIDField("host_bindings.hostname", h.Hostname); err != nil {
		return err
	}
	if err := validateHostIDField("host_bindings.device_id", h.DeviceID); err != nil {
		return err
	}
	return nil
}

var hostIDPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{0,253}$`)

func validateHostIDField(field, val string) error {
	if val == "" {
		return nil
	}
	if !hostIDPattern.MatchString(val) {
		return fmt.Errorf("%s %q malformed (allowed: letters/digits/./_/-, ≤253 chars)", field, val)
	}
	return nil
}

type Header struct {
	SchemaVersion string        `json:"schema_version"`
	ID            string        `json:"id"`
	CreatedAt     string        `json:"created_at"`
	Producer      Producer      `json:"producer"`
	IDs           IDs           `json:"ids"`
	Scope         Scope         `json:"scope"`
	Authority     Authority     `json:"authority"`
	Host          *HostBindings `json:"host_bindings,omitempty"`
	Privacy       string        `json:"privacy"`
	Risk          string        `json:"risk"`
	EvidenceRefs  []string      `json:"evidence_refs"`
	Uncertainty   Uncertainty   `json:"uncertainty"`
}

func (h Header) validate(v *verr, expectSV, idPrefix string) {
	if h.SchemaVersion != expectSV {
		v.addf("schema_version=%q, want %q", h.SchemaVersion, expectSV)
	}
	v.req("id", h.ID)
	if h.ID != "" && idPrefix != "" && !strings.HasPrefix(h.ID, idPrefix) {
		v.addf("id %q must start with %q", h.ID, idPrefix)
	}
	v.req("created_at", h.CreatedAt)
	v.enum("privacy", h.Privacy, Privacies, true)
	v.enum("risk", h.Risk, Risks, true)
	v.enum("authority.source_class", h.Authority.SourceClass, SourceClasses, true)
	v.enum("authority.status", h.Authority.Status, AuthorityStatuses, false)
	v.enum("uncertainty.level", h.Uncertainty.Level, UncertaintyLevels, false)
	if h.Host != nil {
		if err := h.Host.Validate(); err != nil {
			v.addf("%v", err)
		}
	}
}

type Envelope interface {
	Kind() string
	Validate() error
}

type MemoryPolicy struct {
	Ambient      []string `json:"ambient"`
	ExplicitOnly []string `json:"explicit_only"`
	Forbidden    []string `json:"forbidden"`
}
type CapabilityPolicy struct {
	ToolsAllowed     []string `json:"tools_allowed"`
	ToolsOnDemand    []string `json:"tools_available_on_demand"`
	MCPsNotByDefault []string `json:"mcps_not_loaded_by_default"`
}
type MutationPolicy struct {
	RequiresActionIntent      bool `json:"requires_action_intent"`
	IrreversibleRequiresHuman bool `json:"irreversible_requires_human"`
}

type TaskContract struct {
	Intent           string   `json:"intent,omitempty"`
	Mode             string   `json:"mode,omitempty"`
	DesiredOutcome   string   `json:"desired_outcome,omitempty"`
	SuccessPredicate string   `json:"success_predicate,omitempty"`
	NonGoals         []string `json:"non_goals,omitempty"`
	ProofMedium      string   `json:"proof_medium,omitempty"`
}

func (t TaskContract) IsZero() bool {
	return strings.TrimSpace(t.Intent) == "" &&
		strings.TrimSpace(t.Mode) == "" &&
		strings.TrimSpace(t.DesiredOutcome) == "" &&
		strings.TrimSpace(t.SuccessPredicate) == "" &&
		len(t.NonGoals) == 0 &&
		strings.TrimSpace(t.ProofMedium) == ""
}

func (t TaskContract) Validate() error {
	v := &verr{}
	validateTaskContract(v, "task_contract", t)
	return v.result("task_contract")
}

func validateTaskContract(v *verr, field string, task TaskContract) {
	v.enum(field+".mode", task.Mode, RequestedModes, false)
	v.enum(field+".proof_medium", task.ProofMedium, ProofMedia, false)
}

type HookReadiness struct {
	Harness         string                `json:"harness"`
	Hook            string                `json:"hook"`
	NativeBlock     bool                  `json:"native_block"`
	Installed       bool                  `json:"installed"`
	InstalledRef    string                `json:"installed_ref,omitempty"`
	Status          string                `json:"status"`
	AdapterRequired bool                  `json:"adapter_required,omitempty"`
	AdapterCommand  string                `json:"adapter_command,omitempty"`
	Reason          string                `json:"reason,omitempty"`
	Actions         []HookReadinessAction `json:"actions,omitempty"`
}

type HookReadinessAction struct {
	Kind             string `json:"kind"`
	Label            string `json:"label"`
	Command          string `json:"command,omitempty"`
	ExpectedExitCode int    `json:"expected_exit_code,omitempty"`
	ExpectedStatus   string `json:"expected_status,omitempty"`
	Boundary         string `json:"boundary,omitempty"`
	Proof            string `json:"proof,omitempty"`
	Rollback         string `json:"rollback,omitempty"`
	RequiresOperator bool   `json:"requires_operator,omitempty"`
}

type HookRosterEntry struct {
	Ref     string `json:"ref"`
	Harness string `json:"harness"`
	Hook    string `json:"hook"`
	Event   string `json:"event"`
	Matcher string `json:"matcher,omitempty"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

type SourceRev struct {
	Source string `json:"source"`
	Rev    string `json:"rev"`
}
type EffectiveContract struct {
	Header
	ContextKey         string            `json:"context_key,omitempty"`
	Harness            string            `json:"harness"`
	TaskMode           string            `json:"task_mode,omitempty"`
	TaskContract       TaskContract      `json:"task_contract,omitzero"`
	ActiveInstructions []string          `json:"active_instructions"`
	ActiveHooks        []string          `json:"active_hooks"`
	HookRoster         []HookRosterEntry `json:"hook_roster,omitempty"`
	HookReadiness      []HookReadiness   `json:"hook_readiness,omitempty"`
	ActiveDecisions    []string          `json:"active_decisions"`
	ActiveMemory       []string          `json:"active_memory,omitempty"`
	Excluded           []ExcludedRef     `json:"excluded"`
	CapabilityOffers   []CapabilityOffer `json:"capability_offers,omitempty"`
	MemoryPolicy       MemoryPolicy      `json:"memory_policy"`
	CapabilityPolicy   CapabilityPolicy  `json:"capability_policy"`
	MutationPolicy     MutationPolicy    `json:"mutation_policy"`
	SourceRevisions    []SourceRev       `json:"source_revisions"`
	Unknowns           []string          `json:"unknowns"`
	Conflicts          []string          `json:"conflicts"`
}

func (e *EffectiveContract) Kind() string { return "effective_contract" }
func (e *EffectiveContract) Validate() error {
	v := &verr{}
	version := SVEffectiveContract
	if e.SchemaVersion == SVEffectiveContractV01 {
		version = SVEffectiveContractV01
	}
	e.Header.validate(v, version, "contract_")
	if err := e.ValidateSchemaVersion(); err != nil {
		v.addf("%v", err)
	}
	v.req("harness", e.Harness)
	validateTaskContract(v, "task_contract", e.TaskContract)
	if taskMode, contractMode := strings.TrimSpace(e.TaskMode), strings.TrimSpace(e.TaskContract.Mode); taskMode != "" && contractMode != "" && taskMode != contractMode {
		v.addf("task_mode %q conflicts with task_contract.mode %q", taskMode, contractMode)
	}
	validateCapabilityOffers(v, "capability_offers", e.CapabilityOffers)
	validateUniqueSourceRevisions(v, e.SourceRevisions)
	return v.result(e.Kind())
}

type CtxConstraints struct {
	MaxContextChars         int  `json:"max_context_chars"`
	AllowPrivateMemory      bool `json:"allow_private_memory"`
	AllowRawCorpus          bool `json:"allow_raw_corpus"`
	AllowProvisionalReviews bool `json:"allow_provisional_reviews"`
}
type ContextRequest struct {
	Header
	IntentTextRef string         `json:"intent_text_ref,omitempty"`
	Harness       string         `json:"harness"`
	Cwd           string         `json:"cwd,omitempty"`
	TaskGuess     string         `json:"task_guess,omitempty"`
	RequestedMode string         `json:"requested_mode,omitempty"`
	Constraints   CtxConstraints `json:"constraints"`
}

func (e *ContextRequest) Kind() string { return "context_request" }
func (e *ContextRequest) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVContextRequest, "ctxreq_")
	v.req("harness", e.Harness)
	v.enum("requested_mode", e.RequestedMode, RequestedModes, false)
	return v.result(e.Kind())
}

type IncludedRef struct {
	Ref         string  `json:"ref"`
	SourceClass string  `json:"source_class"`
	Reason      string  `json:"reason"`
	Confidence  float64 `json:"confidence"`
	Status      string  `json:"status"`
}
type ExcludedRef struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
}
type CapabilityOfferConstraint struct {
	Kind       string  `json:"kind"`
	Ref        string  `json:"ref"`
	Detail     string  `json:"detail,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}
type CapabilityOffer struct {
	Ref                   string                      `json:"ref"`
	Kind                  string                      `json:"kind"`
	Name                  string                      `json:"name"`
	Score                 float64                     `json:"score"`
	Why                   string                      `json:"why"`
	Required              []CapabilityOfferConstraint `json:"required,omitempty"`
	Conflicts             []CapabilityOfferConstraint `json:"conflicts,omitempty"`
	Harnesses             []CapabilityOfferConstraint `json:"harnesses,omitempty"`
	KnownMissedWhen       []CapabilityOfferConstraint `json:"known_missed_when,omitempty"`
	KnownFalseTriggeredBy []CapabilityOfferConstraint `json:"known_false_triggered_by,omitempty"`
	Evidence              []CapabilityOfferConstraint `json:"evidence,omitempty"`
	ConnectionSurfaces    []CapabilityOfferConstraint `json:"connection_surfaces,omitempty"`
	CostRiskNote          string                      `json:"cost_risk_note,omitempty"`
}

type ActivePosition struct {
	Ref         string `json:"ref"`
	Entity      string `json:"entity"`
	Topic       string `json:"topic"`
	Stance      string `json:"stance"`
	SinceSeq    int64  `json:"since_seq"`
	ChainLength int    `json:"chain_length"`
	Contested   bool   `json:"contested,omitempty"`
	Line        string `json:"line"`
}

type NegativeCard struct {
	Source       string  `json:"source"`
	ApproachKey  string  `json:"approach_key"`
	WhatWasTried string  `json:"what_was_tried,omitempty"`
	WhyItFailed  string  `json:"why_it_failed,omitempty"`
	Ref          string  `json:"ref"`
	Confidence   float64 `json:"confidence,omitempty"`
}

type BodyPackSection struct {
	BudgetTokens        int                `json:"budget_tokens"`
	EstimatedUsedTokens int                `json:"estimated_used_tokens"`
	Bodies              []BodyPackItem     `json:"bodies"`
	Omitted             []BodyPackOmission `json:"omitted"`
}

type BodyPackItem struct {
	Ref             string  `json:"ref"`
	Source          string  `json:"source"`
	Rank            float64 `json:"rank"`
	EstimatedTokens int     `json:"estimated_tokens"`
	SHA256          string  `json:"sha256"`
	Status          string  `json:"status"`
	Text            string  `json:"text"`
}

type BodyPackOmission struct {
	Ref             string  `json:"ref"`
	Rank            float64 `json:"rank"`
	EstimatedTokens int     `json:"estimated_tokens"`
	Reason          string  `json:"reason"`
}

type PeersSection struct {
	ActiveLeases        []PeerLease    `json:"active_leases"`
	ActiveLeasesOmitted int            `json:"active_leases_omitted,omitempty"`
	Lanes               []PeerLaneCard `json:"lanes"`
}

type PeerLease struct {
	WorkID string `json:"work_id"`
	Holder string `json:"holder"`
	Age    string `json:"age"`
	Stale  bool   `json:"stale"`
}

type PeerLaneCard struct {
	Lane            string   `json:"lane"`
	Harness         string   `json:"harness"`
	TopCapabilities []string `json:"top_capabilities"`
	Tendencies      []string `json:"tendencies"`
}

type RetrievalPosture struct {
	Level           string `json:"level"`
	Fallback        string `json:"fallback,omitempty"`
	Authority       string `json:"authority"`
	RequestedEngine string `json:"requested_engine,omitempty"`
	ObservedEngine  string `json:"observed_engine,omitempty"`
	ErrorClass      string `json:"error_class,omitempty"`
}

type ContextPack struct {
	Header
	SummaryMD          string            `json:"summary_md"`
	TaskContract       TaskContract      `json:"task_contract,omitzero"`
	Included           []IncludedRef     `json:"included"`
	Excluded           []ExcludedRef     `json:"excluded"`
	CapabilityOffers   []CapabilityOffer `json:"capability_offers,omitempty"`
	ActiveInstructions []string          `json:"active_instructions"`
	ActiveHooks        []string          `json:"active_hooks"`
	HookRoster         []HookRosterEntry `json:"hook_roster,omitempty"`
	HookReadiness      []HookReadiness   `json:"hook_readiness,omitempty"`
	ActiveDecisions    []string          `json:"active_decisions"`
	ActiveMemory       []string          `json:"active_memory,omitempty"`
	ActivePositions    []ActivePosition  `json:"active_positions,omitempty"`
	Negatives          []NegativeCard    `json:"negatives,omitempty"`
	Peers              *PeersSection     `json:"peers,omitempty"`
	SourceRevisions    []SourceRev       `json:"source_revisions,omitempty"`
	RequiredChecks     []string          `json:"required_checks"`
	Avoid              []string          `json:"avoid"`
	BodyPack           *BodyPackSection  `json:"body_pack,omitempty"`
	Retrieval          *RetrievalPosture `json:"retrieval,omitempty"`
}

func (e *ContextPack) Kind() string { return "context_pack" }
func (e *ContextPack) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVContextPack, "ctx_")
	validateTaskContract(v, "task_contract", e.TaskContract)
	for i, inc := range e.Included {
		v.enum(fmt.Sprintf("included[%d].source_class", i), inc.SourceClass, SourceClasses, true)
		v.enum(fmt.Sprintf("included[%d].status", i), inc.Status, AuthorityStatuses, false)
		v.req(fmt.Sprintf("included[%d].ref", i), inc.Ref)
	}
	validateCapabilityOffers(v, "capability_offers", e.CapabilityOffers)
	validateUniqueSourceRevisions(v, e.SourceRevisions)
	if e.Retrieval != nil {
		validateRetrievalPosture(v, *e.Retrieval)
	}
	for i, pos := range e.ActivePositions {
		v.req(fmt.Sprintf("active_positions[%d].ref", i), pos.Ref)
		v.req(fmt.Sprintf("active_positions[%d].entity", i), pos.Entity)
	}
	for i, neg := range e.Negatives {
		v.req(fmt.Sprintf("negatives[%d].approach_key", i), neg.ApproachKey)
		v.req(fmt.Sprintf("negatives[%d].ref", i), neg.Ref)
	}
	if e.Peers != nil {
		for i, lease := range e.Peers.ActiveLeases {
			v.req(fmt.Sprintf("peers.active_leases[%d].work_id", i), lease.WorkID)
			v.req(fmt.Sprintf("peers.active_leases[%d].holder", i), lease.Holder)
		}
	}
	if e.BodyPack != nil {
		for i, body := range e.BodyPack.Bodies {
			v.req(fmt.Sprintf("body_pack.bodies[%d].ref", i), body.Ref)
			v.req(fmt.Sprintf("body_pack.bodies[%d].sha256", i), body.SHA256)
			v.req(fmt.Sprintf("body_pack.bodies[%d].status", i), body.Status)
		}
		for i, om := range e.BodyPack.Omitted {
			v.req(fmt.Sprintf("body_pack.omitted[%d].ref", i), om.Ref)
			v.req(fmt.Sprintf("body_pack.omitted[%d].reason", i), om.Reason)
		}
	}
	if e.Excluded == nil {
		v.addf("excluded must be present (record what was not loaded and why)")
	}
	return v.result(e.Kind())
}

func validateRetrievalPosture(v *verr, posture RetrievalPosture) {
	v.enum("retrieval.level", posture.Level, retrievalLevels, true)
	if posture.Authority != RetrievalAuthorityCompoundLedger {
		v.addf("retrieval.authority must be %q", RetrievalAuthorityCompoundLedger)
	}
	if posture.RequestedEngine != "" && !retrievalEngineIdentityRe.MatchString(posture.RequestedEngine) {
		v.addf("retrieval.requested_engine must be a 1-64 character lowercase engine identifier")
	}
	if posture.ObservedEngine != "" && !retrievalEngineIdentityRe.MatchString(posture.ObservedEngine) {
		v.addf("retrieval.observed_engine must be a 1-64 character lowercase engine identifier")
	}

	requireLedgerFallback := func() {
		if posture.Fallback != RetrievalFallbackLedgerRanker {
			v.addf("retrieval.fallback must be %q for non-used outcomes", RetrievalFallbackLedgerRanker)
		}
	}

	switch posture.Level {
	case RetrievalLevelUsed:
		v.req("retrieval.requested_engine", posture.RequestedEngine)
		v.req("retrieval.observed_engine", posture.ObservedEngine)
		if posture.Fallback != "" {
			v.addf("retrieval level used must not carry fallback")
		}
		if posture.ErrorClass != "" {
			v.addf("retrieval level used must not carry error_class")
		}
	case RetrievalLevelDegraded:
		requireLedgerFallback()
		v.req("retrieval.requested_engine", posture.RequestedEngine)
		if !oneOf(posture.ErrorClass, retrievalDegradedErrorClasses) {
			v.addf("retrieval level degraded requires a degradable error_class")
		}
	case RetrievalLevelRefused:
		requireLedgerFallback()
		v.req("retrieval.requested_engine", posture.RequestedEngine)
		if !oneOf(posture.ErrorClass, retrievalRefusedErrorClasses) {
			v.addf("retrieval level refused requires an integrity-refusal error_class")
		}
	case RetrievalLevelNotAttempted:
		requireLedgerFallback()
		if posture.ObservedEngine != "" {
			v.addf("retrieval level not_attempted must not carry observed_engine")
		}
		if posture.ErrorClass != "" {
			v.addf("retrieval level not_attempted must not carry error_class")
		}
	}
}

func validateUniqueSourceRevisions(v *verr, revisions []SourceRev) {
	seen := map[string]bool{}
	for _, revision := range revisions {
		source := strings.TrimSpace(revision.Source)
		if source != "" && seen[source] {
			v.addf("duplicate source revision %q", source)
		}
		seen[source] = true
	}
}

func validateCapabilityOffers(v *verr, field string, values []CapabilityOffer) {
	for i, offer := range values {
		prefix := fmt.Sprintf("%s[%d]", field, i)
		v.req(prefix+".ref", offer.Ref)
		v.req(prefix+".kind", offer.Kind)
		v.req(prefix+".name", offer.Name)
		validateCapabilityOfferConstraints(v, prefix+".required", offer.Required)
		validateCapabilityOfferConstraints(v, prefix+".conflicts", offer.Conflicts)
		validateCapabilityOfferConstraints(v, prefix+".harnesses", offer.Harnesses)
		validateCapabilityOfferConstraints(v, prefix+".known_missed_when", offer.KnownMissedWhen)
		validateCapabilityOfferConstraints(v, prefix+".known_false_triggered_by", offer.KnownFalseTriggeredBy)
		validateCapabilityOfferConstraints(v, prefix+".evidence", offer.Evidence)
		validateCapabilityOfferConstraints(v, prefix+".connection_surfaces", offer.ConnectionSurfaces)
	}
}

func validateCapabilityOfferConstraints(v *verr, field string, values []CapabilityOfferConstraint) {
	for i, c := range values {
		prefix := fmt.Sprintf("%s[%d]", field, i)
		v.req(prefix+".kind", c.Kind)
		v.req(prefix+".ref", c.Ref)
	}
}

type GitDeliveryContract struct {
	TargetWorktreeRoot    string `json:"target_worktree_root"`
	RepositoryFingerprint string `json:"repository_fingerprint,omitempty"`
	TargetLocalRef        string `json:"target_local_ref"`
	ExpectedBaseSHA       string `json:"expected_base_sha"`
	PublicationMode       string `json:"publication_mode"`
	PublicationRef        string `json:"publication_ref,omitempty"`
}

type WorkOrigin struct {
	AccountableOwner string `json:"accountable_owner"`
	Actor            string `json:"actor"`
	Harness          string `json:"harness"`
	RequestedModel   string `json:"requested_model"`
	LaneID           string `json:"lane_id"`
	IdentitySource   string `json:"identity_source"`
}

type WorkEnvelope struct {
	Header
	Owner              string                  `json:"owner"`
	CanonicalSurface   string                  `json:"canonical_surface,omitempty"`
	TargetSurface      string                  `json:"target_surface,omitempty"`
	ProposalKind       string                  `json:"proposal_kind,omitempty"`
	ExpectedBaseSHA    string                  `json:"expected_base_sha,omitempty"`
	GitDelivery        *GitDeliveryContract    `json:"git_delivery,omitempty"`
	NonSourceDelivery  []ActionDeliveryBinding `json:"non_source_delivery,omitempty"`
	State              string                  `json:"state"`
	DesiredOutcome     string                  `json:"desired_outcome,omitempty"`
	SuccessPredicate   string                  `json:"success_predicate"`
	NonGoals           []string                `json:"non_goals"`
	ProofMedium        string                  `json:"proof_medium,omitempty"`
	RouteDecisionID    string                  `json:"route_decision_id,omitempty"`
	PolicyDecisionID   string                  `json:"policy_decision_id,omitempty"`
	ActionIntentIDs    []string                `json:"run_ids"`
	RunAttemptIDs      []string                `json:"run_attempt_ids,omitempty"`
	ArtifactIDs        []string                `json:"artifact_ids"`
	VerificationIDs    []string                `json:"verification_ids"`
	MemoryCandidateIDs []string                `json:"memory_candidate_ids"`
	Prediction         *WorkPrediction         `json:"prediction,omitempty"`
	RouteDeviation     *RouteDeviation         `json:"route_deviation,omitempty"`
	PlanClass          string                  `json:"plan_class,omitempty"`
	ReworkOfWorkID     string                  `json:"rework_of_work_id,omitempty"`
	Origin             *WorkOrigin             `json:"origin,omitempty"`
	ExecutionSelection *ExecutionSelection     `json:"execution_selection,omitempty"`
}

type WorkPrediction struct {
	Outcome  string `json:"outcome"`
	MoveType string `json:"move_type,omitempty"`
	Note     string `json:"note,omitempty"`
}

type RouteDeviation struct {
	Lane            string `json:"lane"`
	CapabilityClass string `json:"capability_class,omitempty"`
	CardRef         string `json:"card_ref,omitempty"`
	RiskGrade       string `json:"risk_grade,omitempty"`
}

func (e *WorkEnvelope) Kind() string { return "work" }
func (e *WorkEnvelope) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVWork, "work_")
	if strings.HasPrefix(e.ID, "work_live_") {
		v.addf("id %q occupies the ephemeral %q namespace (reserved for unattributed live-hook mutations); a durable work envelope must mint a durable id", e.ID, "work_live_")
	}
	v.enum("state", e.State, WorkStates, true)
	v.enum("proof_medium", e.ProofMedium, ProofMedia, false)
	v.enum("plan_class", e.PlanClass, PlanClasses, false)
	v.enum("proposal_kind", e.ProposalKind, ProposalKinds, false)
	v.req("owner", e.Owner)
	v.req("success_predicate", e.SuccessPredicate)
	if base := strings.TrimSpace(e.ExpectedBaseSHA); base != "" && !ValidFullGitObjectID(base) {
		v.addf("expected_base_sha must be a lowercase full Git object id (40 or 64 hex characters)")
	}
	if e.GitDelivery != nil {
		validateGitDeliveryContract(v, *e.GitDelivery)
	}
	validateActionDeliveryBindings(v, e.NonSourceDelivery, e.ActionIntentIDs)
	if e.Prediction != nil {
		validateWorkPrediction(v, *e.Prediction)
	}
	if e.RouteDeviation != nil {
		validateRouteDeviation(v, *e.RouteDeviation, e.Prediction)
	}
	validateRunAttemptIDs(v, e.RunAttemptIDs)
	validateReworkOfWorkID(v, e.ReworkOfWorkID, e.ID)
	if e.Origin != nil {
		validateWorkOrigin(v, *e.Origin)
	}
	if e.ExecutionSelection != nil {
		validateExecutionSelection(v, *e.ExecutionSelection)
	}
	return v.result(e.Kind())
}

func validateWorkOrigin(v *verr, origin WorkOrigin) {
	v.req("origin.accountable_owner", origin.AccountableOwner)
	v.req("origin.actor", origin.Actor)
	v.req("origin.harness", origin.Harness)
	v.req("origin.requested_model", origin.RequestedModel)
	v.req("origin.lane_id", origin.LaneID)
	v.enum("origin.identity_source", origin.IdentitySource, []string{"explicit_or_environment", "derived"}, true)
}

func validateReworkOfWorkID(v *verr, reworkOf, selfID string) {
	if reworkOf == "" {
		return
	}
	if !strings.HasPrefix(reworkOf, "work_") || len(reworkOf) <= len("work_") ||
		strings.HasPrefix(reworkOf, "work_live_") || filepath.Base(reworkOf) != reworkOf {
		v.addf("rework_of_work_id %q must be a durable work id (a single path element starting with %q, outside the %q namespace)", reworkOf, "work_", "work_live_")
		return
	}
	if reworkOf == selfID {
		v.addf("rework_of_work_id %q must not point at itself: a work cannot be its own rework", reworkOf)
	}
}

func validateRunAttemptIDs(v *verr, ids []string) {
	for i, id := range ids {
		if strings.TrimSpace(id) == "" {
			v.addf("run_attempt_ids[%d] must not be empty", i)
			continue
		}
		if !strings.HasPrefix(id, "ratt_") {
			v.addf("run_attempt_ids[%d] %q must start with %q (settled in S1; see internal/runattempt.Prefix)", i, id, "ratt_")
		}
	}
}

func validateWorkPrediction(v *verr, p WorkPrediction) {
	v.enum("prediction.outcome", p.Outcome, workCloseOutcomes, true)
	v.enum("prediction.move_type", p.MoveType, MoveTypes, false)
}

func effectiveRouteDeviationGrade(grade string) string {
	switch strings.TrimSpace(grade) {
	case RouteDeviationTidy:
		return RouteDeviationTidy
	case RouteDeviationGate:
		return RouteDeviationGate
	default:
		return RouteDeviationJudge
	}
}

func validateRouteDeviation(v *verr, dev RouteDeviation, prediction *WorkPrediction) {
	v.req("route_deviation.lane", dev.Lane)
	v.enum("route_deviation.risk_grade", dev.RiskGrade, RouteDeviationRiskGrades, false)
	if effectiveRouteDeviationGrade(dev.RiskGrade) == RouteDeviationJudge && prediction == nil {
		v.addf("route_deviation graded %q requires a staked prediction (stake with work create --predicted-outcome …): a judge-grade deviation stakes or is refused, and the advisory EV card's absence is never a bypass", effectiveRouteDeviationGrade(dev.RiskGrade))
	}
}

func validateGitDeliveryContract(v *verr, contract GitDeliveryContract) {
	if contract.RepositoryFingerprint != "" && !validSHA256(strings.TrimSpace(contract.RepositoryFingerprint)) {
		v.addf("git_delivery.repository_fingerprint must be a lowercase SHA-256 hex digest")
	}
	root := strings.TrimSpace(contract.TargetWorktreeRoot)
	if root == "" {
		v.addf("git_delivery.target_worktree_root is required")
	} else {
		if !filepath.IsAbs(root) {
			v.addf("git_delivery.target_worktree_root must be absolute")
		}
		if filepath.Clean(root) != root {
			v.addf("git_delivery.target_worktree_root must be a clean canonical path")
		}
	}
	localRef := strings.TrimSpace(contract.TargetLocalRef)
	if !validBoundGitRef(localRef, "refs/heads/") {
		v.addf("git_delivery.target_local_ref must be a canonical refs/heads/* ref")
	}
	if !ValidFullGitObjectID(strings.TrimSpace(contract.ExpectedBaseSHA)) {
		v.addf("git_delivery.expected_base_sha must be a lowercase full Git object id (40 or 64 hex characters)")
	}
	switch strings.TrimSpace(contract.PublicationMode) {
	case "required":
		publicationRef := strings.TrimSpace(contract.PublicationRef)
		if !validBoundGitRef(publicationRef, "refs/remotes/") {
			v.addf("git_delivery.publication_ref must be a canonical remote-tracking refs/remotes/* ref")
		} else if validBoundGitRef(localRef, "refs/heads/") {
			branch := strings.TrimPrefix(localRef, "refs/heads/")
			_, publicationBranch, found := strings.Cut(strings.TrimPrefix(publicationRef, "refs/remotes/"), "/")
			if !found || publicationBranch != branch {
				v.addf("git_delivery.publication_ref must track the target_local_ref branch")
			}
		}
	case "local_only":
		if strings.TrimSpace(contract.PublicationRef) != "" {
			v.addf("git_delivery.publication_ref must be empty when publication_mode is local_only")
		}
	default:
		v.addf("git_delivery.publication_mode must be required or local_only")
	}
}

func validBoundGitRef(value, prefix string) bool {
	if !strings.HasPrefix(value, prefix) || len(value) <= len(prefix) {
		return false
	}
	if strings.ContainsAny(value, " ~^:?*[\\") || strings.Contains(value, "..") || strings.Contains(value, "//") || strings.HasSuffix(value, "/") || strings.HasSuffix(value, ".") || strings.HasSuffix(value, ".lock") || strings.Contains(value, "@{") {
		return false
	}
	return true
}

func ValidFullGitObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

type ActionTarget struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
}
type EstimatedCost struct {
	USD            *float64 `json:"usd"`
	Tokens         *int     `json:"tokens"`
	HumanReviewMin *int     `json:"human_review_minutes"`
}
type ActionIntent struct {
	Header
	Actor                  string          `json:"actor"`
	Capability             string          `json:"capability"`
	Action                 string          `json:"action"`
	Target                 ActionTarget    `json:"target"`
	Destination            string          `json:"destination,omitempty"`
	ArgumentsHash          string          `json:"arguments_hash,omitempty"`
	InputSources           []SourceBinding `json:"input_sources,omitempty"`
	SchemaRevision         string          `json:"schema_revision,omitempty"`
	SecurityFloorOutcome   string          `json:"security_floor_outcome,omitempty"`
	SecurityReasons        []string        `json:"security_reasons,omitempty"`
	RequiresExactApproval  bool            `json:"requires_exact_approval,omitempty"`
	CapturesWorkInProgress bool            `json:"captures_work_in_progress,omitempty"`
	MutationClass          string          `json:"mutation_class"`
	Reversibility          string          `json:"reversibility"`
	BlastRadius            string          `json:"blast_radius,omitempty"`
	EstimatedCost          EstimatedCost   `json:"estimated_cost"`
	Preview                string          `json:"preview,omitempty"`
	RollbackPlan           string          `json:"rollback_plan,omitempty"`

	DesktopSurface string `json:"desktop_surface,omitempty"`
}

func (e *ActionIntent) Kind() string { return "action_intent" }
func (e *ActionIntent) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVActionIntent, "act_")
	v.req("capability", e.Capability)
	v.enum("mutation_class", e.MutationClass, MutationClasses, true)
	v.enum("reversibility", e.Reversibility, Reversibilities, true)
	if e.SecurityFloorOutcome != "" {
		v.enum("security_floor_outcome", e.SecurityFloorOutcome, []string{"hold", "deny"}, true)
		if len(e.SecurityReasons) == 0 {
			v.addf("security_floor_outcome requires security_reasons")
		}
	}
	if e.MutationClass != "" && e.MutationClass != "read" {
		v.req("target.kind", e.Target.Kind)
		if strings.TrimSpace(e.Target.ID) == "" && strings.TrimSpace(e.Target.Path) == "" {
			v.addf("target.id or target.path is required for mutating action")
		}
	}
	if e.IDs.WorkID == "" {
		v.addf("ids.work_id is required (an action belongs to a work)")
	}
	return v.result(e.Kind())
}

type PolicyDecision struct {
	Header
	ActionIntentID  string   `json:"action_intent_id"`
	Outcome         string   `json:"outcome"`
	Reasons         []string `json:"reasons"`
	Obligations     []string `json:"obligations"`
	StandingGrantID string   `json:"standing_grant_id,omitempty"`
	ExpiresAt       string   `json:"expires_at,omitempty"`
}

func (e *PolicyDecision) Kind() string { return "policy_decision" }
func (e *PolicyDecision) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVPolicyDecision, "pol_")
	v.req("action_intent_id", e.ActionIntentID)
	v.enum("outcome", e.Outcome, PolicyOutcomes, true)
	if e.Outcome == "allow_with_obligations" && len(e.Obligations) == 0 {
		v.addf("outcome=allow_with_obligations requires at least one obligation")
	}
	return v.result(e.Kind())
}

type CapabilityUse struct {
	Ref     string `json:"ref"`
	Skill   string `json:"skill"`
	Trigger string `json:"trigger,omitempty"`
	Lane    string `json:"lane,omitempty"`
	Outcome string `json:"outcome"`
}

type HookEvent struct {
	Header
	Harness             string         `json:"harness"`
	HookName            string         `json:"hook_name"`
	HookCapability      string         `json:"hook_capability,omitempty"`
	InputHash           string         `json:"input_hash,omitempty"`
	SideEffects         []string       `json:"side_effects"`
	OutputRef           string         `json:"output_ref,omitempty"`
	DurationMS          int            `json:"duration_ms"`
	Status              string         `json:"status"`
	FailOpenReason      string         `json:"fail_open_reason,omitempty"`
	PolicyPosture       string         `json:"policy_posture,omitempty"`
	EffectiveOutcome    string         `json:"effective_outcome,omitempty"`
	HarnessExitBehavior string         `json:"harness_exit_behavior,omitempty"`
	EvidencePersistence string         `json:"evidence_persistence,omitempty"`
	CapabilityUse       *CapabilityUse `json:"capability_use,omitempty"`
}

const (
	FailOpenCapabilityAbsent   = "capability_absent"
	FailOpenContextUnavailable = "context_unavailable"
	FailOpenBudgetExceeded     = "budget_exceeded"
)

func (e *HookEvent) Kind() string { return "hook_event" }
func (e *HookEvent) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVHookEvent, "hook_")
	v.req("harness", e.Harness)
	v.enum("hook_name", e.HookName, HookNames, true)
	v.enum("status", e.Status, HookStatuses, true)
	v.enum("fail_open_reason", e.FailOpenReason, FailOpenReasons, false)
	if e.Status != "fail_open" && e.FailOpenReason != "" {
		v.addf("fail_open_reason requires status=fail_open")
	}
	v.enum("policy_posture", e.PolicyPosture, []string{"fail_open", "enforced_block"}, false)
	v.enum("effective_outcome", e.EffectiveOutcome, []string{"allow", "block"}, false)
	v.enum("harness_exit_behavior", e.HarnessExitBehavior, []string{"exit_0", "exit_4"}, false)
	v.enum("evidence_persistence", e.EvidencePersistence, []string{"not_persisted_watchdog_response", "persisted"}, false)
	if e.CapabilityUse != nil {
		v.req("capability_use.ref", e.CapabilityUse.Ref)
		v.req("capability_use.skill", e.CapabilityUse.Skill)
		if !capabilitySkillRe.MatchString(e.CapabilityUse.Skill) {
			v.addf("capability_use.skill must be a 1-128 character lowercase skill identifier")
		}
		v.enum("capability_use.outcome", e.CapabilityUse.Outcome, []string{"used"}, true)
		if e.HookName != "PostToolUse" {
			v.addf("capability_use requires hook_name=PostToolUse")
		}
		if e.CapabilityUse.Ref != "capability://skill:"+e.CapabilityUse.Skill {
			v.addf("capability_use.ref must equal capability://skill:<skill>")
		}
		if len(e.CapabilityUse.Trigger) > 512 {
			v.addf("capability_use.trigger exceeds 512 bytes")
		}
	}
	return v.result(e.Kind())
}

type TraceSource struct {
	System      string `json:"system"`
	Stream      string `json:"stream,omitempty"`
	SourceID    string `json:"source_id,omitempty"`
	SourceKind  string `json:"source_kind,omitempty"`
	EventClass  string `json:"event_class,omitempty"`
	RawRef      string `json:"raw_ref,omitempty"`
	Line        int    `json:"line,omitempty"`
	Quality     string `json:"quality,omitempty"`
	MutationRaw string `json:"mutation_raw,omitempty"`
}

type TraceEnvelope struct {
	Header
	Source          TraceSource `json:"source"`
	Actor           string      `json:"actor,omitempty"`
	StartedAt       string      `json:"started_at,omitempty"`
	EndedAt         string      `json:"ended_at,omitempty"`
	MutationClass   string      `json:"mutation_class"`
	Summary         string      `json:"summary,omitempty"`
	ToolsModelsUsed []string    `json:"tools_models_used"`
	FilesTouched    []string    `json:"files_touched"`
	Outputs         []string    `json:"outputs"`
	Cost            ReceiptCost `json:"cost"`
}

func (e *TraceEnvelope) Kind() string { return "trace_envelope" }
func (e *TraceEnvelope) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVTraceEnvelope, "trace_")
	v.req("source.system", e.Source.System)
	v.enum("mutation_class", e.MutationClass, MutationClasses, true)
	return v.result(e.Kind())
}

type StateDelta struct {
	Changed         bool     `json:"changed"`
	ChangeKnowledge string   `json:"change_knowledge,omitempty"`
	Summary         string   `json:"summary"`
	FilesChanged    []string `json:"files_changed"`
	Artifacts       []string `json:"artifacts"`
	Verification    []string `json:"verification"`
}
type ReceiptCost struct {
	ModelCalls   []string `json:"model_calls"`
	Tokens       *int     `json:"tokens"`
	USDActual    *float64 `json:"usd_actual"`
	USDEstimated *float64 `json:"usd_estimated"`
	HumanMinutes *int     `json:"human_minutes"`
}
type ReceiptSkills struct {
	Used                []string `json:"used"`
	Missed              []string `json:"missed"`
	Referenced          []string `json:"referenced,omitempty"`
	ExplicitNonUse      []string `json:"explicit_non_use,omitempty"`
	NonUseEvidence      string   `json:"non_use_evidence,omitempty"`
	ObservationMethod   string   `json:"observation_method,omitempty"`
	ObservationQuality  string   `json:"observation_quality,omitempty"`
	ApplicationMethod   string   `json:"application_method,omitempty"`
	NonUseMethod        string   `json:"non_use_method,omitempty"`
	NonUseActor         string   `json:"non_use_actor,omitempty"`
	UsedDeclared        bool     `json:"used_declared,omitempty"`
	FalseTriggered      []string `json:"false_triggered,omitempty"`
	Candidate           []string `json:"candidate"`
	CapabilitiesOffered []string `json:"capabilities_offered,omitempty"`
}

func (s ReceiptSkills) ApplicationObserved(ref string) bool {
	if strings.HasPrefix(ref, "claim://") {
		return s.ApplicationMethod == "explicit_declaration"
	}
	return s.ApplicationMethod == "explicit_declaration" || s.ApplicationMethod == "skill_tool_call"
}

func (s ReceiptSkills) ReferenceObserved(ref string) bool {
	if s.ObservationMethod != "transcript_reference_scan" || s.ObservationQuality != "readable" {
		return false
	}
	for _, observed := range s.Referenced {
		if observed == ref {
			return true
		}
	}
	return false
}

func (e Receipt) ExplicitNonUseObserved(ref string) bool {
	if e.Skills.NonUseMethod != "explicit_declaration" || strings.TrimSpace(e.Skills.NonUseEvidence) == "" {
		return false
	}
	if strings.TrimSpace(e.Skills.NonUseActor) == "" || strings.TrimSpace(e.IDs.WorkID) == "" {
		return false
	}
	for _, used := range e.Skills.Used {
		if used == ref {
			return false
		}
	}
	evidenceFound := false
	for _, evidence := range e.EvidenceRefs {
		if evidence == e.Skills.NonUseEvidence {
			evidenceFound = true
		}
	}
	if !evidenceFound {
		return false
	}
	proofFound := false
	for _, proof := range e.ProofRefs {
		if proof == e.Skills.NonUseEvidence {
			proofFound = true
		}
	}
	if !proofFound {
		return false
	}
	for _, declared := range e.Skills.ExplicitNonUse {
		if declared == ref {
			return true
		}
	}
	return false
}

type ReceiptMemory struct {
	Candidates []string `json:"candidates"`
	Promoted   []string `json:"promoted"`
	Parked     []string `json:"parked"`
	Rejected   []string `json:"rejected,omitempty"`
}
type ReceiptNext struct {
	SuggestedWork []string `json:"suggested_work"`
	ReviewTrigger string   `json:"review_trigger,omitempty"`
}

type FailureCause struct {
	SurfaceOutcome string `json:"surface_outcome,omitempty"`
	Mechanism      string `json:"mechanism,omitempty"`
}
type Receipt struct {
	Header
	Outcome         string          `json:"outcome"`
	MoveType        string          `json:"move_type"`
	StateDelta      StateDelta      `json:"state_delta"`
	Cost            ReceiptCost     `json:"cost"`
	Skills          ReceiptSkills   `json:"skills"`
	Memory          ReceiptMemory   `json:"memory"`
	Next            ReceiptNext     `json:"next"`
	ProofRefs       []string        `json:"proof_refs,omitempty"`
	FailureCause    *FailureCause   `json:"failure_cause,omitempty"`
	Surprise        *SurpriseSignal `json:"surprise,omitempty"`
	CapabilityClass string          `json:"capability_class,omitempty"`
}

type SurpriseSignal struct {
	PredictedOutcome  string `json:"predicted_outcome"`
	PredictedMoveType string `json:"predicted_move_type,omitempty"`
	ActualOutcome     string `json:"actual_outcome"`
	ActualMoveType    string `json:"actual_move_type"`
	Diverged          bool   `json:"diverged"`
}

func (e *Receipt) Kind() string { return "receipt" }

func (e Receipt) EffectiveChanged() bool {
	if e.StateDelta.Changed {
		return true
	}
	if e.Outcome != "completed" {
		return false
	}
	proofRefs := e.proofRefs()
	switch e.MoveType {
	case "memory_delta":
		return len(nonEmpty(e.memoryRefs())) > 0
	case "rule_delta":
		return hasPrefixedProof(proofRefs, []string{"failure:", "failure_pattern:", "rule:", "check:", "guard:"})
	case "control_plane_repair", "outward_delta":
		return len(nonEmpty(proofRefs)) > 0
	default:
		return false
	}
}

func (e Receipt) proofRefs() []string {
	proofRefs := append([]string{}, e.ProofRefs...)
	proofRefs = append(proofRefs, e.StateDelta.Artifacts...)
	proofRefs = append(proofRefs, e.StateDelta.Verification...)
	return proofRefs
}

func (e Receipt) memoryRefs() []string {
	refs := append([]string{}, e.Memory.Candidates...)
	refs = append(refs, e.Memory.Promoted...)
	refs = append(refs, e.Memory.Parked...)
	refs = append(refs, e.Memory.Rejected...)
	return refs
}

func (e *Receipt) Validate() error {
	v := &verr{}
	if e.StateDelta.ChangeKnowledge != "" && e.StateDelta.ChangeKnowledge != "unknown" {
		v.addf("state_delta.change_knowledge must be omitted or unknown")
	}
	if e.StateDelta.ChangeKnowledge == "unknown" {
		if e.StateDelta.Changed {
			v.addf("unknown effects cannot assert state_delta.changed")
		}
		if e.Outcome == "completed" || e.Outcome == "no_op" {
			v.addf("completed or no_op receipt requires known effects")
		}
	}

	if len(e.Skills.Referenced) > 0 && (e.Skills.ObservationMethod != "transcript_reference_scan" || e.Skills.ObservationQuality != "readable") {
		v.addf("skills.referenced requires readable transcript_reference_scan")
	}
	if e.Skills.ObservationMethod != "" && e.Skills.ObservationMethod != "transcript_reference_scan" {
		v.addf("skills.observation_method invalid")
	}
	if e.Skills.ObservationQuality != "" && e.Skills.ObservationQuality != "readable" && e.Skills.ObservationQuality != "unobservable" {
		v.addf("skills.observation_quality invalid")
	}
	if e.Skills.ApplicationMethod != "" && e.Skills.ApplicationMethod != "explicit_declaration" && e.Skills.ApplicationMethod != "skill_tool_call" {
		v.addf("skills.application_method invalid")
	}
	if len(e.Skills.ExplicitNonUse) > 0 && strings.TrimSpace(e.Skills.NonUseEvidence) == "" {
		v.addf("skills.explicit_non_use requires skills.non_use_evidence")
	}
	if len(e.Skills.ExplicitNonUse) > 0 {
		if e.Skills.NonUseMethod != "explicit_declaration" {
			v.addf("skills.explicit_non_use requires explicit_declaration method")
		}
		if strings.TrimSpace(e.Skills.NonUseActor) == "" || strings.TrimSpace(e.IDs.WorkID) == "" {
			v.addf("skills.explicit_non_use requires work and actor provenance")
		}
		evidenceFound := false
		for _, ref := range e.EvidenceRefs {
			if ref == e.Skills.NonUseEvidence {
				evidenceFound = true
			}
		}
		if !evidenceFound {
			v.addf("skills.non_use_evidence must appear in evidence_refs")
		}
		proofFound := false
		for _, proof := range e.ProofRefs {
			if proof == e.Skills.NonUseEvidence {
				proofFound = true
			}
		}
		if !proofFound {
			v.addf("skills.non_use_evidence must appear in proof_refs")
		}
		for _, ref := range e.Skills.ExplicitNonUse {
			for _, used := range e.Skills.Used {
				if ref == used {
					v.addf("skills.explicit_non_use contradicts skills.used for %q", ref)
				}
			}
		}
	}
	e.Header.validate(v, SVReceipt, "rec_")
	v.enum("outcome", e.Outcome, ReceiptOutcomes, true)
	v.enum("move_type", e.MoveType, MoveTypes, true)
	if e.CapabilityClass != "" && !ValidCapabilityClassSlug(e.CapabilityClass) {
		v.addf("capability_class must be a lowercase [a-z0-9-] slug of at most 64 chars, got %q", e.CapabilityClass)
	}
	proofRefs := e.proofRefs()
	switch e.MoveType {
	case "outward_delta":
		if e.Outcome == "completed" && !e.StateDelta.Changed && len(nonEmpty(proofRefs)) == 0 {
			v.addf("outward_delta completed requires state_delta.changed=true or proof_refs/artifacts/verification")
		}
	case "memory_delta":
		if len(nonEmpty(e.memoryRefs())) == 0 {
			v.addf("memory_delta requires memory candidate/promoted/parked/rejected ref")
		}
	case "rule_delta":
		if !hasPrefixedProof(proofRefs, []string{"failure:", "failure_pattern:", "rule:", "check:", "guard:"}) {
			v.addf("rule_delta requires failure/rule/check/guard proof_ref")
		}
	case "control_plane_repair":
		if len(nonEmpty(proofRefs)) == 0 {
			v.addf("control_plane_repair requires repair/retirement/gate proof_ref, artifact, or verification")
		}
	}
	return v.result(e.Kind())
}

func nonEmpty(values []string) []string {
	out := []string{}
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

func hasPrefixedProof(values []string, prefixes []string) bool {
	for _, v := range nonEmpty(values) {
		for _, prefix := range prefixes {
			if strings.HasPrefix(v, prefix) {
				return true
			}
		}
	}
	return false
}

type ProjectionRef struct {
	Kind        string  `json:"kind"`
	Ref         string  `json:"ref"`
	Role        string  `json:"role"`
	EvidenceRef string  `json:"evidence_ref,omitempty"`
	Confidence  float64 `json:"confidence,omitempty"`
	Status      string  `json:"status,omitempty"`
}

type Projections struct {
	Memory         []string        `json:"memory"`
	Skill          []string        `json:"skill"`
	Product        []string        `json:"product"`
	Cost           []string        `json:"cost"`
	Risk           []string        `json:"risk"`
	Taste          []string        `json:"taste"`
	Routing        []string        `json:"routing"`
	HumanAttention []string        `json:"human_attention"`
	Typed          []ProjectionRef `json:"typed,omitempty"`
}
type SecondOrder struct {
	FutureBehaviorChanged bool   `json:"future_behavior_changed"`
	ShouldHarden          bool   `json:"should_harden"`
	ShouldCreateRule      bool   `json:"should_create_rule"`
	ShouldDecay           bool   `json:"should_decay"`
	RevisitAt             string `json:"revisit_at,omitempty"`
}

type TransitionCause struct {
	DeltaCause   string   `json:"delta_cause"`
	CausedByRefs []string `json:"caused_by_refs"`
	NextConsumer string   `json:"next_consumer,omitempty"`
}

type BranchRef struct {
	Branch string `json:"branch"`
	Owner  string `json:"owner"`
	Kind   string `json:"kind"`
}

type Transition struct {
	Header
	SourceTraceID string           `json:"source_trace_id,omitempty"`
	BeforeRefs    []string         `json:"before_refs"`
	ActionRefs    []string         `json:"action_refs"`
	AfterRefs     []string         `json:"after_refs"`
	StateDelta    string           `json:"state_delta,omitempty"`
	Projections   Projections      `json:"projections"`
	SecondOrder   SecondOrder      `json:"second_order"`
	Cause         *TransitionCause `json:"cause,omitempty"`
	OpensBranches []BranchRef      `json:"opens_branches,omitempty"`
}

func (e *Transition) Kind() string { return "transition" }
func (e *Transition) Validate() error {
	v := &verr{}
	e.Header.validate(v, SVTransition, "tr_")
	if e.IDs.WorkID == "" {
		v.addf("ids.work_id is required (a transition belongs to a work)")
	}
	for i, p := range e.Projections.Typed {
		v.enum(fmt.Sprintf("projections.typed[%d].kind", i), p.Kind, ProjectionKinds, true)
		v.enum(fmt.Sprintf("projections.typed[%d].role", i), p.Role, ProjectionRoles, true)
		v.req(fmt.Sprintf("projections.typed[%d].ref", i), p.Ref)
	}
	if e.Cause != nil {
		v.enum("cause.delta_cause", e.Cause.DeltaCause, DeltaCauses, true)
		if len(nonEmpty(e.Cause.CausedByRefs)) == 0 {
			v.addf("cause.caused_by_refs requires at least one non-empty ref")
		}
		if e.Cause.NextConsumer != "" && !nextConsumerRe.MatchString(e.Cause.NextConsumer) {
			v.addf("cause.next_consumer must be a consumer slug/ref (no prose), got %q", e.Cause.NextConsumer)
		}
	}
	seenBranches := map[string]bool{}
	for i, b := range e.OpensBranches {
		v.enum(fmt.Sprintf("opens_branches[%d].kind", i), b.Kind, BranchKinds, true)
		if !branchSlugRe.MatchString(b.Branch) {
			v.addf("opens_branches[%d].branch must be a branch slug (no prose), got %q", i, b.Branch)
		} else if seenBranches[b.Branch] {
			v.addf("opens_branches[%d].branch %q duplicates an earlier entry (one statement per branch per transition)", i, b.Branch)
		}
		seenBranches[b.Branch] = true
		if !nextConsumerRe.MatchString(b.Owner) {
			v.addf("opens_branches[%d].owner must be a consumer slug/ref (no prose), got %q", i, b.Owner)
		}
	}
	return v.result(e.Kind())
}

var registry = map[string]func() Envelope{
	SVEffectiveContractV01: func() Envelope { return &EffectiveContract{} },
	SVEffectiveContract:    func() Envelope { return &EffectiveContract{} },
	SVContextRequest:       func() Envelope { return &ContextRequest{} },
	SVContextPack:          func() Envelope { return &ContextPack{} },
	SVWork:                 func() Envelope { return &WorkEnvelope{} },
	SVSourceEnvelope:       func() Envelope { return &SourceEnvelope{} },
	SVActionIntent:         func() Envelope { return &ActionIntent{} },
	SVPolicyDecision:       func() Envelope { return &PolicyDecision{} },
	SVHookEvent:            func() Envelope { return &HookEvent{} },
	SVTraceEnvelope:        func() Envelope { return &TraceEnvelope{} },
	SVReceipt:              func() Envelope { return &Receipt{} },
	SVTransition:           func() Envelope { return &Transition{} },
}

func New(schemaVersion string) Envelope {
	if ctor, ok := registry[schemaVersion]; ok {
		return ctor()
	}
	return nil
}

func Kinds() []string {
	out := make([]string, 0, len(registry))
	for sv, ctor := range registry {
		out = append(out, fmt.Sprintf("%-36s %s", sv, ctor().Kind()))
	}
	sort.Strings(out)
	return out
}

func ValidateBytes(data []byte) (string, error) {
	var probe struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return "", fmt.Errorf("not valid json: %w", err)
	}
	if probe.SchemaVersion == "" {
		return "", errors.New("missing schema_version")
	}
	e := New(probe.SchemaVersion)
	if e == nil {
		return probe.SchemaVersion, fmt.Errorf("unknown schema_version %q", probe.SchemaVersion)
	}
	if err := json.Unmarshal(data, e); err != nil {
		return e.Kind(), fmt.Errorf("decode: %w", err)
	}
	return e.Kind(), e.Validate()
}

func RoundTrip(e Envelope) error {
	b1, err := json.Marshal(e)
	if err != nil {
		return err
	}
	var probe struct {
		SchemaVersion string `json:"schema_version"`
	}
	_ = json.Unmarshal(b1, &probe)
	e2 := New(probe.SchemaVersion)
	if e2 == nil {
		return fmt.Errorf("round-trip: unregistered schema_version %q", probe.SchemaVersion)
	}
	if err := json.Unmarshal(b1, e2); err != nil {
		return err
	}
	b2, err := json.Marshal(e2)
	if err != nil {
		return err
	}
	if !bytes.Equal(b1, b2) {
		return fmt.Errorf("round-trip mismatch for %s", e.Kind())
	}
	return nil
}
