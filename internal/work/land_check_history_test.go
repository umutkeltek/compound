package work

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoricalPublicationClose(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                         string
		firstOrigin, behind, profile bool
	}{
		{"published", false, false, false}, {"native", false, false, true}, {"local with first origin", true, false, true}, {"lagging main", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
			files := map[string]string{}
			if tc.profile {
				files[CanonicalConsumerContractPath] = routeXcodeProofContract
			}
			repo, base, candidate := landedRepoWithProfile(t, files)
			contract := publishedGitDelivery(repo, base)
			if tc.firstOrigin {
				contract = localGitDelivery(repo, base)
			} else {
				landingGit(t, repo, "remote", "add", "origin", originRenameRemoteA)
			}
			landingGit(t, repo, "update-ref", historicalMainRef, candidate)
			store := newStore(t)
			w := landingDeliveryWork(t, store, contract, "verify published app history", candidate, now)
			if tc.firstOrigin {
				landingGit(t, repo, "remote", "add", "origin", originRenameRemoteA)
				_, err := store.Advance(w.ID, AdvanceInput{To: "verifying", Actor: "codex", GitDelivery: localGitDelivery(repo, base), PreviousOrigin: "(none)"}, now.Add(4*time.Minute))
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.behind {
				landingGit(t, repo, "reset", "--soft", base)
			}
			writeLandingFile(t, filepath.Join(repo, "later.txt"), "preserve me")
			opts := LandCheckOptions{Actor: "codex", CandidateTipSHA: candidate}
			report, err := store.LandCheck(w.ID, opts, now.Add(5*time.Minute))
			if err != nil || report.Status == "landed" {
				t.Fatalf("ordinary path: %+v %v", report, err)
			}
			opts.HistoricalPublication = true
			report, err = store.LandCheck(w.ID, opts, now.Add(6*time.Minute))
			if err != nil || report.Recorded || !report.validHistoricalPublication() || report.ProofVerificationRef != historicalPublicationPrefix+candidate || report.CandidateContainedInTarget == tc.behind || !strings.Contains(report.NextAction, "later.txt") {
				t.Fatalf("dry run: %+v %v", report, err)
			}
			opts.Record = true
			report, err = store.LandCheck(w.ID, opts, now.Add(7*time.Minute))
			if err != nil || !report.Recorded {
				t.Fatalf("record: %+v %v", report, err)
			}
			landingGit(t, repo, "update-ref", historicalMainRef, base)
			input := CloseInput{Outcome: "completed", MoveType: "outward_delta", Actor: "codex", Summary: "published app", ProofRefs: []string{report.EvidenceRef}}
			if _, err := store.Close(w.ID, input, now.Add(8*time.Minute)); err == nil || !strings.Contains(err.Error(), "origin/main does not contain") {
				t.Fatalf("withdrawn publication: %v", err)
			}
			landingGit(t, repo, "update-ref", historicalMainRef, candidate)
			closed, err := store.Close(w.ID, input, now.Add(9*time.Minute))
			if err != nil || closed.Work.State != "completed" {
				t.Fatalf("close: %v %s", err, closed.Work.State)
			}
		})
	}
}

func TestHistoricalPublicationBoundaries(t *testing.T) {
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		files map[string]string
		when  time.Time
		want  string
	}{
		{"Compound", map[string]string{"go.mod": routeCompoundGoMod}, now, "root Go modules"},
		{"new work", nil, now.AddDate(0, 1, 0), "recorded before"},
		{"unpublished", nil, now, "origin/main does not contain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, base, candidate := landedRepoWithProfile(t, tc.files)
			landingGit(t, repo, "remote", "add", "origin", originRenameRemoteA)
			landingGit(t, repo, "update-ref", historicalMainRef, candidate)
			store := newStore(t)
			w := landingDeliveryWork(t, store, publishedGitDelivery(repo, base), "refuse unsupported historical claim", candidate, tc.when)
			if tc.name == "unpublished" {
				landingGit(t, repo, "update-ref", historicalMainRef, base)
			}
			_, err := store.LandCheck(w.ID, LandCheckOptions{CandidateTipSHA: candidate, HistoricalPublication: true}, tc.when.Add(5*time.Minute))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
}
