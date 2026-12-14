package product

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"compound/internal/candidates"
	"compound/internal/home"
)

const ContentDraftSchemaVersion = "compound.content_draft.v0.1"

const (
	ContentDraftStateProposed        = "proposed"
	ContentDraftStateParked          = "parked"
	ContentDraftStateOperationalized = "operationalized"
	ContentDraftStateRejected        = "rejected"
	ContentDraftStatePosted          = "posted"
	ContentDraftStateScheduled       = "scheduled"
)

var contentDraftMediaKinds = map[string]bool{
	"image": true,
	"video": true,
}

var contentDraftPlatforms = map[string]bool{
	"x":         true,
	"bluesky":   true,
	"threads":   true,
	"instagram": true,
	"tiktok":    true,
	"facebook":  true,
	"reddit":    true,
}

var contentDraftPlatformAliases = map[string]string{
	"twitter": "x",
}

func ContentDraftPlatforms() []string {
	out := make([]string, 0, len(contentDraftPlatforms))
	for name := range contentDraftPlatforms {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func canonicalContentDraftPlatform(platform string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(platform))
	if canonical, ok := contentDraftPlatformAliases[name]; ok {
		name = canonical
	}
	return name, contentDraftPlatforms[name]
}

type ContentDraftInput struct {
	ProductID    string
	Platform     string
	Body         string
	VoicePackRef string
	EvidenceRefs []string
	ExpiresAt    time.Time
	Media        []ContentDraftMediaInput
}

type ContentDraftMediaInput struct {
	Kind     string
	Bytes    []byte
	MIMEType string
	AltText  string
	Adapter  string
	Model    string
	Prompt   string
	Params   map[string]string
}

type ContentDraftMedia struct {
	Kind      string            `json:"kind"`
	Ref       string            `json:"ref"`
	MIMEType  string            `json:"mime_type,omitempty"`
	AltText   string            `json:"alt_text,omitempty"`
	Adapter   string            `json:"adapter,omitempty"`
	Model     string            `json:"model,omitempty"`
	PromptRef string            `json:"prompt_ref,omitempty"`
	Params    map[string]string `json:"params,omitempty"`
}

type ContentDraftPostInput struct {
	RemoteID   string
	URL        string
	ReceiptRef string
}

type ContentDraftPost struct {
	Platform   string `json:"platform"`
	RemoteID   string `json:"remote_id"`
	URL        string `json:"url,omitempty"`
	PostedAt   string `json:"posted_at"`
	ReceiptRef string `json:"receipt_ref,omitempty"`
}

type ContentDraft struct {
	SchemaVersion string                  `json:"schema_version"`
	ID            string                  `json:"id"`
	Kind          string                  `json:"kind"`
	ProductID     string                  `json:"product_id"`
	Platform      string                  `json:"platform"`
	BodyRef       string                  `json:"body_ref"`
	VoicePackRef  string                  `json:"voice_pack_ref,omitempty"`
	EvidenceRefs  []string                `json:"evidence_refs,omitempty"`
	Media         []ContentDraftMedia     `json:"media,omitempty"`
	Approval      *ContentApproval        `json:"approval,omitempty"`
	Outbound      *ContentOutboundAttempt `json:"outbound,omitempty"`
	Post          *ContentDraftPost       `json:"post,omitempty"`
	Schedule      *ContentDraftSchedule   `json:"schedule,omitempty"`
	State         string                  `json:"state"`
	CreatedAt     string                  `json:"created_at"`
	ExpiresAt     string                  `json:"expires_at"`
	AdjudicatedAt string                  `json:"adjudicated_at,omitempty"`
	Warnings      []string                `json:"warnings,omitempty"`
}

func RecordContentDraft(homePath string, in ContentDraftInput, now time.Time) (ContentDraft, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return ContentDraft{}, fmt.Errorf("COMPOUND_HOME required")
	}
	productID := strings.TrimSpace(in.ProductID)
	if productID == "" {
		return ContentDraft{}, fmt.Errorf("product_id required")
	}
	platform, ok := canonicalContentDraftPlatform(in.Platform)
	if !ok {
		return ContentDraft{}, fmt.Errorf("platform %q not in allowlist (%s)", in.Platform, strings.Join(ContentDraftPlatforms(), "|"))
	}
	if strings.TrimSpace(in.Body) == "" {
		return ContentDraft{}, fmt.Errorf("draft body required")
	}
	if in.ExpiresAt.IsZero() {
		return ContentDraft{}, fmt.Errorf("expiry timestamp required: stale marketing must never post")
	}
	store, err := home.NewArtifactStore(homePath)
	if err != nil {
		return ContentDraft{}, err
	}
	bodyRef, err := store.Put([]byte(in.Body))
	if err != nil {
		return ContentDraft{}, err
	}
	media, err := custodyContentDraftMedia(store, in.Media)
	if err != nil {
		return ContentDraft{}, err
	}
	createdAt := now.UTC()
	id := stableID("cdraft_", productID, platform, bodyRef, strconv.FormatInt(createdAt.UnixNano(), 10))
	draft := ContentDraft{
		SchemaVersion: ContentDraftSchemaVersion,
		ID:            id,
		Kind:          string(candidates.ContentDraft),
		ProductID:     productID,
		Platform:      platform,
		BodyRef:       bodyRef,
		Media:         media,
		VoicePackRef:  strings.TrimSpace(in.VoicePackRef),
		EvidenceRefs:  compact(in.EvidenceRefs),
		State:         ContentDraftStateProposed,
		CreatedAt:     createdAt.Format(time.RFC3339),
		ExpiresAt:     in.ExpiresAt.UTC().Format(time.RFC3339),
		Warnings:      modelCatalogStalenessWarnings(homePath, in.Body),
	}
	if err := candidates.WriteCandidate(homePath, candidates.ContentDraft, id, &draft); err != nil {
		return ContentDraft{}, err
	}
	return draft, nil
}

func ReadContentDraft(homePath, id string) (ContentDraft, error) {
	homePath = strings.TrimSpace(homePath)
	id = strings.TrimSpace(id)
	var draft ContentDraft
	if err := candidates.ReadCandidate(homePath, candidates.ContentDraft, id, &draft); err != nil {
		return ContentDraft{}, err
	}
	if draft.ID == "" {
		draft.ID = id
	}
	return draft, nil
}

func ListContentDrafts(homePath, productFilter string) ([]ContentDraft, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return nil, fmt.Errorf("COMPOUND_HOME required")
	}
	dir := filepath.Join(homePath, candidates.InboxDir(candidates.ContentDraft))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	productFilter = strings.TrimSpace(productFilter)
	var drafts []ContentDraft
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		draft, err := ReadContentDraft(homePath, strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			return nil, err
		}
		if productFilter != "" && draft.ProductID != productFilter {
			continue
		}
		drafts = append(drafts, draft)
	}
	sort.Slice(drafts, func(i, j int) bool {
		if drafts[i].CreatedAt == drafts[j].CreatedAt {
			return drafts[i].ID < drafts[j].ID
		}
		return drafts[i].CreatedAt < drafts[j].CreatedAt
	})
	return drafts, nil
}

func ParkContentDraft(homePath, id string, now time.Time) (ContentDraft, error) {
	return adjudicateContentDraft(homePath, id, ContentDraftStateParked, now, false)
}

func OperationalizeContentDraft(homePath, id string, now time.Time) (ContentDraft, error) {
	return adjudicateContentDraft(homePath, id, ContentDraftStateOperationalized, now, true)
}

func custodyContentDraftMedia(store *home.ArtifactStore, in []ContentDraftMediaInput) ([]ContentDraftMedia, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]ContentDraftMedia, 0, len(in))
	for _, m := range in {
		kind := strings.ToLower(strings.TrimSpace(m.Kind))
		if !contentDraftMediaKinds[kind] {
			return nil, fmt.Errorf("media kind %q not in allowlist (image|video)", m.Kind)
		}
		if len(m.Bytes) == 0 {
			return nil, fmt.Errorf("media kind %q carries no bytes: a draft must not claim an asset it does not hold", kind)
		}
		ref, err := store.Put(m.Bytes)
		if err != nil {
			return nil, err
		}
		entry := ContentDraftMedia{
			Kind:     kind,
			Ref:      ref,
			MIMEType: strings.TrimSpace(m.MIMEType),
			AltText:  strings.TrimSpace(m.AltText),
			Adapter:  strings.TrimSpace(m.Adapter),
			Model:    strings.TrimSpace(m.Model),
			Params:   m.Params,
		}
		if prompt := strings.TrimSpace(m.Prompt); prompt != "" {
			promptRef, err := store.Put([]byte(prompt))
			if err != nil {
				return nil, err
			}
			entry.PromptRef = promptRef
		}
		out = append(out, entry)
	}
	return out, nil
}

type ContentDraftScheduleInput struct {
	ScheduleID  string
	ScheduledAt string
	ReceiptRef  string
}

type ContentDraftSchedule struct {
	Platform    string `json:"platform"`
	ScheduleID  string `json:"schedule_id"`
	ScheduledAt string `json:"scheduled_at,omitempty"`
	AckedAt     string `json:"acked_at"`
	ReceiptRef  string `json:"receipt_ref,omitempty"`
}

func MarkContentDraftScheduled(homePath, id string, in ContentDraftScheduleInput, now time.Time) (ContentDraft, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return ContentDraft{}, fmt.Errorf("COMPOUND_HOME required")
	}
	scheduleID := strings.TrimSpace(in.ScheduleID)
	if scheduleID == "" {
		return ContentDraft{}, fmt.Errorf("schedule reservation id required: a scheduler ack without it is a claim, not an observable fact")
	}
	if scheduledAt := strings.TrimSpace(in.ScheduledAt); scheduledAt != "" {
		if _, err := time.Parse(time.RFC3339, scheduledAt); err != nil {
			return ContentDraft{}, fmt.Errorf("schedule acceptance publish time %q is not RFC3339: %w", scheduledAt, err)
		}
	}
	record, draft, err := readContentOutbound(homePath, id)
	if err != nil {
		return ContentDraft{}, err
	}
	if draft.Outbound != nil {
		return ContentDraft{}, fmt.Errorf("draft has an outbound attempt; use typed reconciliation")
	}
	if draft.State == ContentDraftStatePosted {
		return ContentDraft{}, fmt.Errorf("draft %s is already posted as %q: a public post is terminal", draft.ID, draft.Post.RemoteID)
	}
	if draft.State == ContentDraftStateScheduled {
		return ContentDraft{}, fmt.Errorf("draft %s is already scheduled as %q: rescheduling requires withdrawing the accepted reservation first (no withdraw door in v0.1)", draft.ID, draft.Schedule.ScheduleID)
	}
	if draft.State != ContentDraftStateOperationalized {
		return ContentDraft{}, fmt.Errorf("draft %s is %q: only an operationalized draft may be scheduled", draft.ID, draft.State)
	}
	draft.State = ContentDraftStateScheduled
	draft.AdjudicatedAt = now.UTC().Format(time.RFC3339)
	draft.Schedule = &ContentDraftSchedule{
		Platform:    draft.Platform,
		ScheduleID:  scheduleID,
		ScheduledAt: strings.TrimSpace(in.ScheduledAt),
		AckedAt:     now.UTC().Format(time.RFC3339),
		ReceiptRef:  strings.TrimSpace(in.ReceiptRef),
	}
	replaced, err := candidates.ReplaceCandidateIfCurrent(homePath, record, draft)
	if err != nil {
		return ContentDraft{}, err
	}
	if !replaced.Replaced {
		return ContentDraft{}, fmt.Errorf("draft generation changed; retry from current state")
	}
	return draft, nil
}

func MarkContentDraftPosted(homePath, id string, in ContentDraftPostInput, now time.Time) (ContentDraft, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return ContentDraft{}, fmt.Errorf("COMPOUND_HOME required")
	}
	remoteID := strings.TrimSpace(in.RemoteID)
	if remoteID == "" {
		return ContentDraft{}, fmt.Errorf("platform remote id required: posted without it is a claim, not a fact")
	}
	record, draft, err := readContentOutbound(homePath, id)
	if err != nil {
		return ContentDraft{}, err
	}
	if draft.Outbound != nil {
		return ContentDraft{}, fmt.Errorf("draft has an outbound attempt; use typed reconciliation")
	}
	if draft.State == ContentDraftStatePosted {
		return ContentDraft{}, fmt.Errorf("draft %s is already posted as %q: a public post is terminal", draft.ID, draft.Post.RemoteID)
	}
	if draft.State != ContentDraftStateOperationalized && draft.State != ContentDraftStateScheduled {
		return ContentDraft{}, fmt.Errorf("draft %s is %q: only an operationalized or scheduled draft may be posted", draft.ID, draft.State)
	}
	draft.State = ContentDraftStatePosted
	draft.AdjudicatedAt = now.UTC().Format(time.RFC3339)
	draft.Post = &ContentDraftPost{
		Platform:   draft.Platform,
		RemoteID:   remoteID,
		URL:        strings.TrimSpace(in.URL),
		PostedAt:   now.UTC().Format(time.RFC3339),
		ReceiptRef: strings.TrimSpace(in.ReceiptRef),
	}
	replaced, err := candidates.ReplaceCandidateIfCurrent(homePath, record, draft)
	if err != nil {
		return ContentDraft{}, err
	}
	if !replaced.Replaced {
		return ContentDraft{}, fmt.Errorf("draft generation changed; retry from current state")
	}
	return draft, nil
}

func RejectContentDraft(homePath, id string, now time.Time) (ContentDraft, error) {
	return adjudicateContentDraft(homePath, id, ContentDraftStateRejected, now, false)
}

func adjudicateContentDraft(homePath, id, newState string, now time.Time, requireFresh bool) (ContentDraft, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return ContentDraft{}, fmt.Errorf("COMPOUND_HOME required")
	}
	record, draft, err := readContentOutbound(homePath, id)
	if err != nil {
		return ContentDraft{}, err
	}
	if draft.Outbound != nil || (draft.Approval != nil && newState != ContentDraftStateRejected) {
		return ContentDraft{}, fmt.Errorf("draft has a frozen approval or outbound owner; use its recovery command")
	}
	if draft.State == ContentDraftStatePosted {
		return ContentDraft{}, fmt.Errorf("draft %s is already posted: a public post cannot be re-adjudicated to %q", draft.ID, newState)
	}
	if draft.State == ContentDraftStateScheduled {
		return ContentDraft{}, fmt.Errorf("draft %s is scheduled as %q: withdraw the transport reservation before re-adjudicating to %q", draft.ID, draft.Schedule.ScheduleID, newState)
	}
	if requireFresh {
		expiresAt, perr := time.Parse(time.RFC3339, draft.ExpiresAt)
		if perr != nil {
			return ContentDraft{}, fmt.Errorf("draft %s has unparseable expiry %q: %w", draft.ID, draft.ExpiresAt, perr)
		}
		if !now.Before(expiresAt) {
			return ContentDraft{}, fmt.Errorf("draft %s expired at %s: stale marketing must never post", draft.ID, draft.ExpiresAt)
		}
	}
	draft.State = newState
	draft.AdjudicatedAt = now.UTC().Format(time.RFC3339)
	replaced, err := candidates.ReplaceCandidateIfCurrent(homePath, record, draft)
	if err != nil {
		return ContentDraft{}, err
	}
	if !replaced.Replaced {
		return ContentDraft{}, fmt.Errorf("draft generation changed; retry from current state")
	}
	return draft, nil
}
