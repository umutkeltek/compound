package director

import (
	"sort"
	"strings"
	"time"

	"compound/internal/reviewartifact"
)

const decisionPreparationStaleAfter = 2 * time.Hour

func decisionPreparationCandidates(homePath string, now time.Time) ([]candidate, error) {
	report, err := reviewartifact.Queue(homePath, reviewartifact.QueueOptions{}, now)
	if err != nil {
		return nil, err
	}
	return briefableCandidates(report, now, decisionPreparationStaleAfter), nil
}

func briefableCandidates(report reviewartifact.QueueReport, now time.Time, staleAfter time.Duration) []candidate {
	itemByAreaID := make(map[string]reviewartifact.QueueItem, len(report.Items))
	for _, item := range report.Items {
		itemByAreaID[item.Area+"\x00"+item.ID] = item
	}
	var out []candidate
	for _, group := range report.Groups {
		info, ok := evaluateBriefableGroup(group, itemByAreaID, now, staleAfter)
		if !ok {
			continue
		}
		out = append(out, decisionPreparationCandidate(info))
	}
	return out
}

type briefableGroup struct {
	Area           string
	Key            string
	ContextLabel   string
	MemberIDs      []string
	StaleSince     string
	NoActionReason string
	EvidenceRefs   []string
}

func evaluateBriefableGroup(group reviewartifact.QueueGroup, itemByAreaID map[string]reviewartifact.QueueItem, now time.Time, staleAfter time.Duration) (briefableGroup, bool) {
	if group.Band != reviewartifact.BandNeedsYou {
		return briefableGroup{}, false
	}
	members := make([]reviewartifact.QueueItem, 0, len(group.ItemIDs))
	for _, id := range group.ItemIDs {
		if item, ok := itemByAreaID[group.Area+"\x00"+id]; ok {
			members = append(members, item)
		}
	}
	if len(members) == 0 {
		return briefableGroup{}, false
	}
	if groupHasWiredAction(group, members) {
		return briefableGroup{}, false
	}
	for _, m := range members {
		if m.Brief != nil {
			return briefableGroup{}, false
		}
	}
	freshest, ok := freshestCreatedAt(members)
	if !ok || now.Sub(freshest) <= staleAfter {
		return briefableGroup{}, false
	}

	memberIDs := make([]string, 0, len(members))
	for _, m := range members {
		memberIDs = append(memberIDs, m.ID)
	}
	sort.Strings(memberIDs)
	memberIDs = reviewartifact.Unique(memberIDs)

	noAction := firstNonEmpty(group.TerminalReason, "owner has not wired a one-click action for this group")
	staleSince := freshest.UTC().Format(time.RFC3339)

	refs := []string{
		"review_group:" + group.Area + ":" + group.Key,
		"decision_preparation_stale_since:" + staleSince,
		"decision_preparation_threshold:" + staleAfter.String(),
		"decision_preparation_no_action:" + slug(noAction),
	}
	for _, id := range memberIDs {
		refs = append(refs, "review:"+reviewRefForAreaID(group.Area, id))
	}
	refs = append(refs, group.EvidenceRefs...)

	return briefableGroup{
		Area:           group.Area,
		Key:            group.Key,
		ContextLabel:   firstNonEmpty(group.ContextLabel, group.Area, "reviews"),
		MemberIDs:      memberIDs,
		StaleSince:     staleSince,
		NoActionReason: noAction,
		EvidenceRefs:   compactRefs(refs),
	}, true
}

func groupHasWiredAction(group reviewartifact.QueueGroup, members []reviewartifact.QueueItem) bool {
	if group.SafeBatchAction != nil {
		return true
	}
	for _, m := range members {
		if len(m.Actions) > 0 {
			return true
		}
	}
	return false
}

func freshestCreatedAt(members []reviewartifact.QueueItem) (time.Time, bool) {
	var freshest time.Time
	found := false
	for _, m := range members {
		ts := strings.TrimSpace(m.CreatedAt)
		if ts == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, ts)
		if err != nil {
			continue
		}
		if !found || parsed.After(freshest) {
			freshest = parsed
			found = true
		}
	}
	return freshest, found
}

func reviewRefForAreaID(area, id string) string {
	if strings.TrimSpace(area) == "" {
		return id
	}
	return area + "/" + id
}

func decisionPreparationCandidate(info briefableGroup) candidate {
	consequence := "Admitting this prepares a decision brief so this card arrives translated before you next look at it"
	memberList := strings.Join(info.MemberIDs, ", ")
	planItem := info.MemberIDs[0]
	groupRef := info.Area + "/" + info.Key

	return candidate{
		Kind:             "decision_preparation",
		SourceID:         info.Area + ":" + info.Key,
		Title:            "Prepare a decision brief for " + info.ContextLabel,
		Consequence:      consequence,
		CapabilityClass:  "classify-extract",
		Owner:            "compound-reviews",
		CanonicalSurface: "director:decision-preparation:" + info.Area + ":" + info.Key,
		SuccessPredicate: "Prepare a compound.decision_brief.v0.1 sidecar for each member of needs-you group " + groupRef + " via `compound reviews brief-plan`, without resolving, applying, or mutating any underlying review artifact",
		DesiredOutcome:   consequence,
		Command:          []string{"compound", "reviews", "brief-plan", "--item", planItem, "--json"},
		RequiredInputs: []string{
			"needs-you group " + groupRef + " member ids: " + memberList,
			"run `compound reviews brief-plan --item <member-id> --json` for EACH member to get its exact write path, evidence refs, and the compound.decision_brief.v0.1 schema",
			"the decision-brief schema compound.decision_brief.v0.1 (headline, findings[] each with an evidence_ref, options[], recommendation, prepared_by)",
		},
		ExpectedValidation: []string{
			"`compound reviews --json` shows a valid <id>.brief.json sidecar for every member of " + groupRef,
			"the underlying artifacts' status and band are unchanged — the brief is propose-only",
		},
		StopConditions: []string{
			"a member already carries a valid decision brief",
			"the group gained a wired one-click action",
			"an underlying artifact was resolved, archived, or superseded",
		},
		Boundary:     "prepare propose-only decision-brief sidecars only; never resolve, apply, adjudicate, or mutate any underlying review artifact, its status, or its band",
		Proof:        "a valid compound.decision_brief.v0.1 sidecar exists for each member of " + groupRef + ", and the console card renders the translation with a 'prepared by <lane>' provenance chip",
		EvidenceRefs: info.EvidenceRefs,
		CreatedAt:    info.StaleSince,
	}
}
