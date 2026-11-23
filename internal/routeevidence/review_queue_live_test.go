package routeevidence

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/reviewartifact"
)

// A promote review whose target level is already the live claim answers
// itself. It is filed without touching the artifact, and it reopens when the
// live claim differs from the recommendation.
func TestFilePromotionsAlreadyLiveFollowsTheLiveClaim(t *testing.T) {
	homePath := t.TempDir()
	now := time.Date(2026, 7, 18, 9, 0, 0, 0, time.UTC)
	if err := home.Init(homePath, "test", now); err != nil {
		t.Fatal(err)
	}
	review := PromotionReview{
		SchemaVersion: PromotionReviewSchemaVersion, ID: "route_promotion_live_fixture",
		CreatedAt: now.Format(time.RFC3339), Status: "review_required", Recommendation: "promote",
		Reason: "evidence meets criteria", LaneID: "fixture-judge", CapabilityClass: "classify-extract",
		CurrentClaimLevel: "capable", RecommendedClaimLevel: "primary", EvidenceRefs: []string{"route_fixture"},
	}
	if _, err := reviewartifact.Write(homePath, routePromotionReviewArea, review.ID, review, " ", "# Route promotion\n"); err != nil {
		t.Fatal(err)
	}
	writeClaim := func(level string) {
		t.Helper()
		body := "version: 1\npurpose: fixture\ncapability_classes: [classify-extract]\nmodels:\n  fixture-judge:\n    lane: fixture judge\n    harness: claude_code\n    tier: cheap\n    packet_ceiling: single-file\n    capabilities: {classify-extract: {level: " + level + ", evidence: fixture}}\nrouting_defaults:\n  classify-extract: [fixture-judge]\n"
		if err := os.MkdirAll(filepath.Join(homePath, "registries"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ModelCapabilitiesPath(homePath), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	queue := func() reviewartifact.QueueItem {
		t.Helper()
		report, err := reviewartifact.Queue(homePath, reviewartifact.QueueOptions{Area: routePromotionReviewArea}, now.Add(time.Minute))
		if err != nil || len(report.Items) != 1 {
			t.Fatalf("queue = %+v, %v", report.Items, err)
		}
		AnnotatePromotionReviewQueue(&report)
		FilePromotionsAlreadyLive(&report, homePath)
		reviewartifact.Recount(&report)
		return report.Items[0]
	}

	writeClaim("capable")
	if item := queue(); item.Band != reviewartifact.BandNeedsYou || len(item.Actions) != 1 {
		t.Fatalf("an open promotion was filed: %+v", item)
	}
	writeClaim("primary")
	before, err := os.ReadFile(filepath.Join(homePath, "reviews", routePromotionReviewArea, review.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	item := queue()
	if item.Band != reviewartifact.BandFiled || len(item.Actions) != 0 || item.Readiness != "no_action" {
		t.Fatalf("a promotion already live stayed open: %+v", item)
	}
	after, err := os.ReadFile(item.JSONPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("filing changed the review artifact (%v)", err)
	}
	if err := os.Remove(ModelCapabilitiesPath(homePath)); err != nil {
		t.Fatal(err)
	}
	if item := queue(); item.Band != reviewartifact.BandNeedsYou {
		t.Fatalf("an unreadable registry filed the review: %+v", item)
	}
}
