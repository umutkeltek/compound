package director

import (
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/routeevidence"
)

func TestDraftSupersedesMatchingReviewCard(t *testing.T) {
	home := t.TempDir()
	if _, err := routeevidence.ImportModelCapabilitiesYAML(home, filepath.Join("..", "..", "fixtures", "route", "model-capabilities.yaml"), directorTestNow); err != nil {
		t.Fatalf("import route fixture: %v", err)
	}
	now := directorTestNow
	for i, ev := range []string{"event one", "event two", "event three", "event four"} {
		sids := []string{
			signalIDFor(i, 1),
			signalIDFor(i, 2),
		}
		seedStarvedProduct(t, home, productOther(i+1), ev, "gsc_clicks", sids, now)
	}
	alphaSigs := []string{"sig_alpha_1", "sig_alpha_2", "sig_alpha_3"}
	seedStarvedProduct(t, home, "product:alpha-app", "After public release, the angler-intent subtitle", "gsc_clicks", alphaSigs, now)

	report, err := Propose(home, Options{Apply: false, Now: now})
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	var alphaDraft *Proposal
	for i, p := range report.Proposals {
		if p.Kind != "product_hypothesis_draft" {
			continue
		}
		if hasProductIDRef(p.EvidenceRefs, "product:alpha-app") {
			alphaDraft = &report.Proposals[i]
			break
		}
	}
	if alphaDraft == nil {
		t.Fatalf("draft for (product:alpha-app, …) must be proposed after supersession; proposals=%+v skipped=%+v", report.Proposals, report.Skipped)
	}

	for _, p := range report.Proposals {
		if p.Kind != "product_signal_without_hypothesis" {
			continue
		}
		if hasProductIDRef(p.EvidenceRefs, "product:alpha-app") {
			t.Fatalf("(alpha, X) review card must be superseded by draft, but appeared in Proposals: %+v", p)
		}
	}

	var alphaReviewSkip *SkippedCandidate
	for i, s := range report.Skipped {
		if s.Kind != "product_signal_without_hypothesis" {
			continue
		}
		if hasProductIDRef(s.EvidenceRefs, "product:alpha-app") {
			alphaReviewSkip = &report.Skipped[i]
			break
		}
	}
	if alphaReviewSkip == nil {
		t.Fatalf("(alpha, X) review card must be in Skipped with reason=superseded_by_draft; got %+v", report.Skipped)
	}
	if alphaReviewSkip.Reason != "superseded_by_draft" {
		t.Fatalf("(alpha, X) review card skip reason = %q, want %q", alphaReviewSkip.Reason, "superseded_by_draft")
	}
	if len(alphaReviewSkip.EvidenceRefs) == 0 {
		t.Fatalf("(alpha, X) review card skip must carry evidence refs, got %+v", alphaReviewSkip)
	}
}

func TestDraftDoesNotSuppressUnrelatedReviewCard(t *testing.T) {
	home := t.TempDir()
	if _, err := routeevidence.ImportModelCapabilitiesYAML(home, filepath.Join("..", "..", "fixtures", "route", "model-capabilities.yaml"), directorTestNow); err != nil {
		t.Fatalf("import route fixture: %v", err)
	}
	now := directorTestNow
	seedStarvedProduct(t, home, "product:beta-app", "Google Search Console report snapshot observed", "gsc_clicks",
		[]string{"sig_beta_1", "sig_beta_2"}, now)
	seedStarvedProduct(t, home, "product:gamma-app", "Pro IAP price step", "app_store_connect_iap_units",
		[]string{"sig_gamma_1", "sig_gamma_2", "sig_gamma_3"}, now)

	report, err := Propose(home, Options{Apply: false, Now: now})
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	var betaReview *Proposal
	for i, p := range report.Proposals {
		if p.Kind != "product_signal_without_hypothesis" {
			continue
		}
		if hasProductIDRef(p.EvidenceRefs, "product:beta-app") {
			betaReview = &report.Proposals[i]
			break
		}
	}
	if betaReview == nil {
		t.Fatalf("(beta, …) review card must still be proposed — supersession must not leak across product boundaries; proposals=%+v", report.Proposals)
	}

	var gammaDraft *Proposal
	for i, p := range report.Proposals {
		if p.Kind != "product_hypothesis_draft" {
			continue
		}
		if hasProductIDRef(p.EvidenceRefs, "product:gamma-app") {
			gammaDraft = &report.Proposals[i]
			break
		}
	}
	if gammaDraft == nil {
		t.Fatalf("(gamma, …) draft must be proposed; proposals=%+v", report.Proposals)
	}

	for _, p := range report.Proposals {
		if hasProductIDRef(p.EvidenceRefs, "product:beta-app") && hasProductIDRef(p.EvidenceRefs, "product:gamma-app") {
			t.Fatalf("proposal must not combine beta and gamma refs: %+v", p)
		}
	}
}

func TestReviewOnlyCardStillProposed(t *testing.T) {
	home := t.TempDir()
	if _, err := routeevidence.ImportModelCapabilitiesYAML(home, filepath.Join("..", "..", "fixtures", "route", "model-capabilities.yaml"), directorTestNow); err != nil {
		t.Fatalf("import route fixture: %v", err)
	}
	now := directorTestNow
	seedStarvedProduct(t, home, "product:delta-app", "tiny change delta", "iap_units",
		[]string{"sig_delta_1", "sig_delta_2"}, now)

	report, err := Propose(home, Options{Apply: false, Now: now})
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	var deltaReview *Proposal
	for i, p := range report.Proposals {
		if p.Kind != "product_signal_without_hypothesis" {
			continue
		}
		if hasProductIDRef(p.EvidenceRefs, "product:delta-app") {
			deltaReview = &report.Proposals[i]
			break
		}
	}
	if deltaReview == nil {
		t.Fatalf("review-only product (delta) must still be proposed; proposals=%+v skipped=%+v", report.Proposals, report.Skipped)
	}
}

func hasProductIDRef(refs []string, productID string) bool {
	for _, ref := range refs {
		if strings.HasPrefix(ref, "product_loop:"+productID) {
			return true
		}
		if strings.HasPrefix(ref, "product_action_card:") {
			if strings.Contains(ref, normalizeIDForTest(productID)) {
				return true
			}
		}
	}
	return false
}

func normalizeIDForTest(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastUnderscore := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastUnderscore = false
		default:
			if !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	return strings.Trim(b.String(), "_")
}

func signalIDFor(productIdx, signalIdx int) string {
	return "sig_sup_" + string(rune('a'+productIdx)) + "_" + string(rune('1'+signalIdx-1))
}

func productOther(n int) string {
	return "product:other-" + string(rune('a'+n-1))
}
