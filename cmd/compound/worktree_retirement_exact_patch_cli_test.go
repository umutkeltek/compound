package main

import (
	"bytes"
	"compound/internal/authority"
	"compound/internal/home"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuthorityWorktreeRetireCLIRefusesWhitespaceOnlyTwinWithUnrelatedRecovery(t *testing.T) {
	for _, tc := range []struct {
		name          string
		recovery      func(t *testing.T, fixture worktreeRetirementCLIFixture) string
		wantEligible  bool
		wantRelation  string
		wantBlockedBy []string
	}{
		{
			name:          "unrelated text recovery",
			recovery:      func(_ *testing.T, fixture worktreeRetirementCLIFixture) string { return fixture.recoveryRef },
			wantBlockedBy: []string{"recovery_evidence_not_full_bundle_with_tip", "candidate_contains_unique_commits"},
		},
		{
			name: "bundle of another branch",
			recovery: func(t *testing.T, fixture worktreeRetirementCLIFixture) string {
				return writeWorktreeRetirementCLIRecoveryBundle(t, fixture.repo, filepath.Join(filepath.Dir(fixture.repo), "main.bundle"), "refs/heads/main")
			},
			wantBlockedBy: []string{"recovery_evidence_not_full_bundle_with_tip", "candidate_contains_unique_commits"},
		},
		{
			name: "full bundle of the twin",
			recovery: func(t *testing.T, fixture worktreeRetirementCLIFixture) string {
				return writeWorktreeRetirementCLIRecoveryBundle(t, fixture.repo, filepath.Join(filepath.Dir(fixture.repo), "twin.bundle"), fixture.candidateRef)
			},
			wantEligible: true,
			wantRelation: authority.WorktreeCandidateArchivedUnique,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			t.Setenv("COMPOUND_HOME", homePath)
			releaseRetirementRecoveryStore(t, homePath)
			if err := home.Init(homePath, "test", cliTestNow); err != nil {
				t.Fatal(err)
			}
			fixture := newWorktreeRetirementCLIFixture(t, homePath)
			fixture.recoveryRef = writeWorktreeRetirementCLIRecoveryProof(t, filepath.Join(filepath.Dir(fixture.repo), "notes.bundle"), []byte("candidate recovery body"))
			runLandingCLIGit(t, fixture.worktree, "switch", "-c", "different", fixture.candidateTip+"^")
			if err := os.WriteFile(filepath.Join(fixture.worktree, "candidate.txt"), []byte("candi date\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			runLandingCLIGit(t, fixture.worktree, "add", "candidate.txt")
			runLandingCLIGit(t, fixture.worktree, "commit", "-m", "differs by whitespace")
			fixture.candidateRef = "refs/heads/different"
			fixture.candidateTip = landingCLIOutput(t, fixture.worktree, "rev-parse", "HEAD")
			if cherry := landingCLIOutput(t, fixture.repo, "cherry", "main", fixture.candidateRef); !strings.HasPrefix(cherry, "-") {
				t.Fatalf("fixture must fool git cherry: %q", cherry)
			}
			recoveryRef := tc.recovery(t, fixture)
			previousLiveness := worktreeRetirementCLILiveness
			worktreeRetirementCLILiveness = cliUnusedWorktreeLiveness{}
			t.Cleanup(func() { worktreeRetirementCLILiveness = previousLiveness })

			var stdout, stderr bytes.Buffer
			code := runAuthorityWorktreeRetire(homePath, []string{
				"plan", "--repo", fixture.repo, "--worktree", fixture.worktree,
				"--ref", fixture.candidateRef, "--authority-ref", "refs/heads/main",
				"--publication-ref", "refs/remotes/origin/main",
				"--owner-work", fixture.ownerWorkID, "--source-work", fixture.sourceWorkID,
				"--recovery-ref", recoveryRef, "--json",
			}, &stdout, &stderr, cliTestNow.Add(10*time.Minute))
			var planned struct {
				Plan authority.WorktreeRetirementPlan `json:"plan"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &planned); err != nil {
				t.Fatalf("decode plan code=%d: %v\nstdout=%s\nstderr=%s", code, err, stdout.String(), stderr.String())
			}
			if planned.Plan.CandidateRelation == authority.WorktreeCandidatePatchEquivalent {
				t.Fatalf("whitespace-only twin classified patch_equivalent: %+v", planned.Plan)
			}
			if planned.Plan.Eligible != tc.wantEligible {
				t.Fatalf("eligible=%v want %v blockers=%v", planned.Plan.Eligible, tc.wantEligible, planned.Plan.BlockReasons)
			}
			if tc.wantRelation != "" && planned.Plan.CandidateRelation != tc.wantRelation {
				t.Fatalf("relation=%s want %s", planned.Plan.CandidateRelation, tc.wantRelation)
			}
			for _, want := range tc.wantBlockedBy {
				found := false
				for _, reason := range planned.Plan.BlockReasons {
					if strings.Contains(reason, want) {
						found = true
					}
				}
				if !found {
					t.Fatalf("blockers=%v missing %s", planned.Plan.BlockReasons, want)
				}
			}
			if !tc.wantEligible && code == 0 {
				t.Fatalf("blocked plan exited 0")
			}
		})
	}
}
