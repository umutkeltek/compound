package product

import (
	"strings"
	"testing"
)

func TestParseContentPostImageRefusesNegativeStatus(t *testing.T) {
	cases := []struct {
		name          string
		image         string
		wantSubstring string
	}{
		{"status failed", `{"id":"r-1","status":"failed"}`, "failed"},
		{"status error", `{"id":"r-1","status":"error"}`, "error"},
		{"status rejected", `{"id":"r-1","status":"rejected"}`, "rejected"},
		{"type error", `{"id":"r-1","type":"error"}`, "error"},
		{"status with explicit reason", `{"id":"r-1","status":"failed","error":"publication rejected"}`, "publication rejected"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseContentPostImage([]byte(tc.image), postResultNow)
			if err == nil {
				t.Fatalf("a post-image carrying an explicit negative status/type must be refused; got nil err for %s", tc.image)
			}
			if !strings.Contains(err.Error(), tc.wantSubstring) {
				t.Fatalf("refusal must surface the platform's own status: got %q, want substring %q", err.Error(), tc.wantSubstring)
			}
			parsed, _ := parseContentPostImage([]byte(tc.image), postResultNow)
			if parsed.Kind != "" {
				t.Fatalf("refusal must not silently classify as %q", parsed.Kind)
			}
		})
	}
}

func TestParseContentPostImageAcceptsPositiveStatus(t *testing.T) {
	cases := []string{
		`{"id":"r-1","status":"ok"}`,
		`{"id":"r-1","status":"published"}`,
		`{"id":"r-1","status":"succeeded"}`,
	}
	for _, image := range cases {
		t.Run(image, func(t *testing.T) {
			parsed, err := parseContentPostImage([]byte(image), postResultNow)
			if err != nil {
				t.Fatalf("positive status must classify as publication, got err %v", err)
			}
			if parsed.Kind != postImageKindPublication {
				t.Fatalf("parsed.Kind = %q, want %q", parsed.Kind, postImageKindPublication)
			}
			if parsed.RemoteID != "r-1" {
				t.Fatalf("RemoteID = %q, want r-1", parsed.RemoteID)
			}
		})
	}
}

func TestParseContentPostImageRefusesTrailingJSON(t *testing.T) {
	image := `{"id":"r-1","status":"ok"}` + "\n" + `{"id":"r-2","status":"ok"}`
	_, err := parseContentPostImage([]byte(image), postResultNow)
	if err == nil {
		t.Fatalf("a post-image with trailing JSON must be refused as a transport contract violation")
	}
	if !strings.Contains(err.Error(), "trailing") && !strings.Contains(err.Error(), "single") && !strings.Contains(err.Error(), "more than one") {
		t.Fatalf("refusal must name the contract violation: %v", err)
	}

	homePath := t.TempDir()
	draft := operationalizedDraft(t, homePath)
	_, err = RecordContentPostResult(homePath, draft.ID, []byte(image), "rec_x", postResultNow)
	if err == nil {
		t.Fatalf("RecordContentPostResult must propagate the contract violation, not record a posted state")
	}
	after, readErr := ReadContentDraft(homePath, draft.ID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if after.State != ContentDraftStateOperationalized {
		t.Fatalf("refused post-image changed draft state to %q; record must be untouched", after.State)
	}
}
