package product

import (
	"strings"
	"testing"
	"time"
)

var platformNow = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

func recordOnPlatform(t *testing.T, homePath, platform string) (ContentDraft, error) {
	t.Helper()
	return RecordContentDraft(homePath, ContentDraftInput{
		ProductID: "product:prod_synth_a",
		Platform:  platform,
		Body:      "synthetic body for platform falsifiers",
		ExpiresAt: platformNow.Add(336 * time.Hour),
	}, platformNow)
}

func TestContentDraftAcceptsEveryOperatorApprovedPlatform(t *testing.T) {
	for _, platform := range []string{"x", "bluesky", "threads", "instagram", "tiktok", "facebook", "reddit"} {
		t.Run(platform, func(t *testing.T) {
			homePath := t.TempDir()
			draft, err := recordOnPlatform(t, homePath, platform)
			if err != nil {
				t.Fatalf("platform %q must be accepted: %v", platform, err)
			}
			if draft.Platform != platform {
				t.Fatalf("stored platform = %q, want %q", draft.Platform, platform)
			}
		})
	}
}

func TestContentDraftNormalizesTwitterToX(t *testing.T) {
	homePath := t.TempDir()
	draft, err := recordOnPlatform(t, homePath, "Twitter")
	if err != nil {
		t.Fatalf("twitter must be accepted as an alias: %v", err)
	}
	if draft.Platform != "x" {
		t.Fatalf("stored platform = %q, want canonical \"x\": one destination must never have two stored names", draft.Platform)
	}
	if _, ok := contentDraftPlatforms["twitter"]; ok {
		t.Fatal("twitter must be an alias, not a member of the canonical set")
	}
}

func TestContentDraftStillRefusesUnknownPlatform(t *testing.T) {
	homePath := t.TempDir()
	_, err := recordOnPlatform(t, homePath, "myspace")
	if err == nil {
		t.Fatal("an unknown platform must still be refused")
	}
	if !strings.Contains(err.Error(), "myspace") {
		t.Fatalf("refusal must name the offending platform, got: %v", err)
	}
}

func TestPlatformRefusalListsTheLiveAllowlist(t *testing.T) {
	homePath := t.TempDir()
	_, err := recordOnPlatform(t, homePath, "myspace")
	if err == nil {
		t.Fatal("want refusal")
	}
	for platform := range contentDraftPlatforms {
		if !strings.Contains(err.Error(), platform) {
			t.Fatalf("refusal must list live platform %q (derived from the allowlist, not restated), got: %v", platform, err)
		}
	}
	if got := ContentDraftPlatforms(); len(got) != len(contentDraftPlatforms) {
		t.Fatalf("ContentDraftPlatforms() returned %d names for %d platforms", len(got), len(contentDraftPlatforms))
	}
	for i := 1; i < len(ContentDraftPlatforms()); i++ {
		if ContentDraftPlatforms()[i-1] >= ContentDraftPlatforms()[i] {
			t.Fatalf("ContentDraftPlatforms() must be sorted for stable output: %v", ContentDraftPlatforms())
		}
	}
}
