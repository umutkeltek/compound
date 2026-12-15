package product

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"compound/internal/candidates"
)

const HypothesisDraftExpectedEffectPlaceholder = "OPERATOR MUST WRITE: what should %s do after %s?"

const HypothesisDraftScopePlaceholder = "review window required"

func MintHypothesisDraftCandidate(homePath, productID, changeEvent string, metrics, signalIDs, evidenceRefs []string, now time.Time) (string, error) {
	homePath = strings.TrimSpace(homePath)
	productID = strings.TrimSpace(productID)
	changeEvent = strings.TrimSpace(changeEvent)
	if homePath == "" {
		return "", fmt.Errorf("compound product MintHypothesisDraftCandidate: COMPOUND_HOME required")
	}
	if productID == "" {
		return "", fmt.Errorf("compound product MintHypothesisDraftCandidate: product_id required")
	}
	if changeEvent == "" {
		return "", fmt.Errorf("compound product MintHypothesisDraftCandidate: change_event required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	stableMetrics := compact(metrics)
	stableSignals := compact(signalIDs)
	if existingID, exists, err := hypothesisDraftAlreadyExists(homePath, productID, changeEvent); err != nil {
		return "", err
	} else if exists {
		return existingID, nil
	}
	observationWindow := observationWindowForDraft(homePath, stableSignals)
	primaryMetric := "the metric"
	if len(stableMetrics) > 0 {
		primaryMetric = stableMetrics[0]
	}
	expectedEffect := fmt.Sprintf(HypothesisDraftExpectedEffectPlaceholder, primaryMetric, changeEvent)
	refs := append([]string{}, evidenceRefs...)
	for _, id := range stableSignals {
		refs = append(refs, "product_signal:"+id)
	}
	refs = compact(refs)
	candidate := HypothesisCandidate{
		SchemaVersion:     ProductHypothesisCandidate,
		ID:                hypothesisDraftCandidateID(productID, changeEvent),
		Kind:              string(candidates.ProductHypothesis),
		ProductID:         productID,
		ChangeEvent:       changeEvent,
		ExpectedEffect:    expectedEffect,
		Metrics:           stableMetrics,
		ObservationWindow: observationWindow,
		Result:            "unknown",
		NextAction:        "operator reviews the draft and replaces the placeholder expected_effect before hypothesis-plan",
		Verdict:           candidates.Park,
		EvidenceRefs:      refs,
		CreatedAt:         now.UTC().Format(time.RFC3339),
	}
	if err := writeHypothesisCandidate(homePath, candidate); err != nil {
		return "", fmt.Errorf("compound product MintHypothesisDraftCandidate: write candidate: %w", err)
	}
	return candidate.ID, nil
}

func hypothesisDraftAlreadyExists(homePath, productID, changeEvent string) (string, bool, error) {
	existing, err := loadHypotheses(homePath)
	if err != nil {
		return "", false, err
	}
	normalizedChange := normalizeIDPart(changeEvent)
	for _, h := range existing {
		if strings.TrimSpace(h.ProductID) != strings.TrimSpace(productID) {
			continue
		}
		if normalizeIDPart(h.ChangeEvent) != normalizedChange {
			continue
		}
		if !hypothesisDraftVerdictRecognized(h.Verdict) {
			continue
		}
		id := strings.TrimSpace(h.ID)
		if id == "" {
			continue
		}
		return id, true, nil
	}
	return "", false, nil
}

func hypothesisDraftVerdictRecognized(verdict string) bool {
	switch strings.TrimSpace(verdict) {
	case "", candidates.Park, candidates.Promote, candidates.Operationalize, candidates.Reject, candidates.NoPromote:
		return true
	}
	return false
}

func observationWindowForDraft(homePath string, signalIDs []string) string {
	if len(signalIDs) == 0 {
		return HypothesisDraftScopePlaceholder
	}
	signals, err := loadSignals(homePath)
	if err != nil {
		return HypothesisDraftScopePlaceholder
	}
	want := make(map[string]struct{}, len(signalIDs))
	for _, id := range signalIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			want[id] = struct{}{}
		}
	}
	var earliest, latest time.Time
	for _, s := range signals {
		if _, ok := want[s.ID]; !ok {
			continue
		}
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(s.ObservedAt))
		if err != nil {
			continue
		}
		if earliest.IsZero() || at.Before(earliest) {
			earliest = at
		}
		if latest.IsZero() || at.After(latest) {
			latest = at
		}
	}
	if earliest.IsZero() || latest.IsZero() {
		return HypothesisDraftScopePlaceholder
	}
	return earliest.UTC().Format("2006-01-02") + ".." + latest.UTC().Format("2006-01-02")
}

func hypothesisDraftCandidateID(productID, changeEvent string) string {
	productID = strings.TrimSpace(productID)
	changeEvent = strings.TrimSpace(changeEvent)
	sum := sha256.Sum256([]byte("hypdraft|" + productID + "|" + changeEvent))
	return "hyp_draft_" + hex.EncodeToString(sum[:])[:12]
}

func ReadHypothesisDraftCandidate(homePath, id string) (HypothesisCandidate, error) {
	var c HypothesisCandidate
	if err := candidates.ReadCandidate(homePath, candidates.ProductHypothesis, id, &c); err != nil {
		return HypothesisCandidate{}, err
	}
	if strings.TrimSpace(c.ID) == "" {
		c.ID = id
	}
	return c, nil
}
