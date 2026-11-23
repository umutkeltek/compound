package routeevidence

import (
	"strings"

	"compound/internal/reviewartifact"
)

// FilePromotionsAlreadyLive files an open promote or demote review whose
// recommended level is already the live claim in the model-capabilities
// authority. An authority change recorded after the review (for example an
// operator go applied straight to the registry) answers the question the
// review asks, so it is not counted as a decision left for anyone.
//
// The review artifact, any recorded hold and the live claim stay unchanged.
// The item reopens by itself as soon as the live claim differs from the
// recommendation. A registry that cannot be read leaves the queue as it was.
func FilePromotionsAlreadyLive(report *reviewartifact.QueueReport, homePath string) {
	if report == nil || strings.TrimSpace(homePath) == "" {
		return
	}
	var manifest *ModelCapabilitiesManifest
	for i := range report.Items {
		item := &report.Items[i]
		if item.Area != routePromotionReviewArea || item.Band != reviewartifact.BandNeedsYou || item.Resolution != nil {
			continue
		}
		review, ok := promotionReviewFromQueueItem(*item)
		recommendation := strings.TrimSpace(review.Recommendation)
		if !ok || strings.TrimSpace(review.Status) != promotionReviewStatusReviewRequired ||
			(recommendation != promotionRecommendationPromote && recommendation != promotionRecommendationDemote) {
			continue
		}
		target := strings.TrimSpace(review.RecommendedClaimLevel)
		if target == "" {
			continue
		}
		if manifest == nil {
			loaded, _, err := LoadModelCapabilitiesFromHome(homePath)
			if err != nil {
				return
			}
			manifest = &loaded
		}
		model, ok := manifest.Models[strings.TrimSpace(review.LaneID)]
		if !ok {
			continue
		}
		claim, ok := model.Capabilities[strings.TrimSpace(review.CapabilityClass)]
		if !ok || strings.TrimSpace(claim.Level) != target {
			continue
		}
		item.Readiness = "no_action"
		item.BlockedReason = ""
		item.Actions = nil
		item.NextAction = "live " + ModelCapabilitiesAuthorityRef + " already declares " + target + " for " +
			review.LaneID + " " + review.CapabilityClass + "; the review reopens if the live claim changes"
		item.EvidenceRefs = reviewartifact.UniqueSorted(append(item.EvidenceRefs, ModelCapabilitiesAuthorityRef))
		annotatePromotionOperatorCard(item, review, reviewartifact.BandFiled, "already live")
	}
}
