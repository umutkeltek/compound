package product

import (
	"strings"
	"testing"
)

func TestParseContentPostImageRefusesUnreadableOutcomeClaim(t *testing.T) {
	for _, tc := range []struct {
		name          string
		image         string
		wantSubstring string
	}{
		{"status processing", `{"id":"r-1","status":"processing"}`, "processing"},
		{"status pending", `{"id":"r-1","status":"pending"}`, "pending"},
		{"status in review", `{"id":"r-1","status":"in_review"}`, "in_review"},
		{"unknown vendor word", `{"post_id":"r-2","status":"awaiting_moderation"}`, "awaiting_moderation"},
		{"type carries the claim", `{"id":"r-3","type":"processing"}`, "processing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseContentPostImage([]byte(tc.image), postResultNow)
			if err == nil {
				t.Fatalf("an unreadable outcome claim must be refused, not published; got nil err for %s", tc.image)
			}
			if parsed.Kind != "" {
				t.Fatalf("refusal must not classify the image as %q", parsed.Kind)
			}
			if !strings.Contains(err.Error(), tc.wantSubstring) {
				t.Fatalf("refusal must quote the platform's own claim: got %q, want substring %q", err.Error(), tc.wantSubstring)
			}
			if !strings.Contains(err.Error(), "ambiguous") {
				t.Fatalf("refusal must name the ambiguity so the caller can reconcile: %v", err)
			}
		})
	}
}

func TestParseContentPostImageRefusesUnprovenSuccessVocabulary(t *testing.T) {
	for _, status := range []string{"sent", "complete", "completed", "live", "posted", "success"} {
		t.Run(status, func(t *testing.T) {
			image := `{"id":"r-1","status":"` + status + `"}`
			parsed, err := parseContentPostImage([]byte(image), postResultNow)
			if err == nil {
				t.Fatalf("an unproven success word must be refused, not published; got nil err for %s", image)
			}
			if parsed.Kind != "" {
				t.Fatalf("refusal must not classify the image as %q", parsed.Kind)
			}
			if !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), status) {
				t.Fatalf("refusal must name the ambiguity and quote the platform's word: %v", err)
			}
		})
	}
}

func TestRecordContentPostResultLeavesAmbiguousImageForReconciliation(t *testing.T) {
	homePath := t.TempDir()
	draft := operationalizedDraft(t, homePath)

	if _, err := RecordContentPostResult(homePath, draft.ID,
		[]byte(`{"id":"r-1","status":"processing"}`), "rec_x", postResultNow); err == nil {
		t.Fatal("an ambiguous post-image must be refused loudly, not recorded as a post")
	}
	after, err := ReadContentDraft(homePath, draft.ID)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if after.State != ContentDraftStateOperationalized {
		t.Fatalf("ambiguous post-image moved the draft to %q; it must stay reconcilable", after.State)
	}
	if after.Post != nil {
		t.Fatalf("ambiguous post-image wrote a post record: %+v", after.Post)
	}
}

func TestParseContentPostImageKeepsProvenAnswersGreen(t *testing.T) {
	for _, tc := range []struct {
		name     string
		image    string
		wantKind contentPostImageKind
		wantID   string
	}{
		{"positive status ok", `{"id":"1899","url":"https://example.invalid/p/1899","status":"ok"}`, postImageKindPublication, "1899"},
		{"positive status published", `{"id":"r-1","status":"published"}`, postImageKindPublication, "r-1"},
		{"positive status succeeded", `{"id":"r-1","status":"succeeded"}`, postImageKindPublication, "r-1"},
		{"explicit publication, numeric id", `{"post_id":1730000000000000123,"status":"published"}`, postImageKindPublication, "1730000000000000123"},
		{"explicit publication, fixture transport shape", `{"remote_id":"post-synth","status":"published","verified":true}`, postImageKindPublication, "post-synth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseContentPostImage([]byte(tc.image), postResultNow)
			if err != nil {
				t.Fatalf("proven publication answer refused: %v", err)
			}
			if parsed.Kind != tc.wantKind {
				t.Fatalf("Kind = %q, want %q", parsed.Kind, tc.wantKind)
			}
			if parsed.RemoteID != tc.wantID {
				t.Fatalf("RemoteID = %q, want %q", parsed.RemoteID, tc.wantID)
			}
		})
	}
}

func TestParseContentPostImageKeepsSchedulingAcceptancesGreen(t *testing.T) {
	for _, tc := range []struct {
		name           string
		image          string
		wantScheduleID string
	}{
		{"explicit marker", `{"schedule_id":"job-1","status":"scheduled"}`, "job-1"},
		{"queued marker", `{"job_id":"job-2","type":"queued"}`, "job-2"},
		{"future publish date", `{"scheduled_id":"job-3","date":"2026-09-01T09:00:00Z"}`, "job-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseContentPostImage([]byte(tc.image), postResultNow)
			if err != nil {
				t.Fatalf("scheduling acceptance refused: %v", err)
			}
			if parsed.Kind != postImageKindScheduleAck {
				t.Fatalf("Kind = %q, want %q", parsed.Kind, postImageKindScheduleAck)
			}
			if parsed.ScheduleID != tc.wantScheduleID {
				t.Fatalf("ScheduleID = %q, want %q", parsed.ScheduleID, tc.wantScheduleID)
			}
		})
	}
}

func TestParseContentPostImageRefusesAnyTrailingInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		image string
	}{
		{"second object", `{"id":"x"} {"id":"y"}`},
		{"garbage tail", `{"id":"x"} garbage`},
		{"stray close brace", `{"id":"x"}}`},
		{"stray close bracket", `{"id":"x"}]`},
		{"wrapped in an array tail", `{"id":"x"},{"id":"y"}]`},
		{"trailing scalar", `{"id":"x"} 7`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseContentPostImage([]byte(tc.image), postResultNow)
			if err == nil {
				t.Fatalf("a post-image with trailing input must be refused as a transport contract violation: %s", tc.image)
			}
			if parsed.Kind != "" {
				t.Fatalf("refusal must not classify the image as %q", parsed.Kind)
			}
			if !strings.Contains(err.Error(), "trailing") && !strings.Contains(err.Error(), "more than one") {
				t.Fatalf("refusal must name the contract violation: %v", err)
			}
		})
	}
}
