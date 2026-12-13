package work

import (
	"fmt"
	"time"

	"compound/internal/envelope"
)

const historicalPublicationPrefix = "git-origin-main:"
const historicalMainRef = "refs/remotes/origin/main"

func (s *Store) checkHistoricalPublication(w envelope.WorkEnvelope, r *LandCheckReport) error {
	if w.State != "verifying" || r.CandidateTipSHA == r.ExpectedBaseSHA {
		return fmt.Errorf("historical publication requires verifying work with a distinct candidate")
	}
	if !r.CandidateContainedInTarget && !r.allowsLaggingTarget() {
		return fmt.Errorf("historical publication requires the bound target to contain the candidate or be a lagging published main")
	}
	if r.PublicationMode == "required" && r.PublicationRef != historicalMainRef {
		return fmt.Errorf("historical publication cannot replace the bound publication ref %s", r.PublicationRef)
	}
	events, err := s.eventsFor(w.ID)
	if err != nil {
		return err
	}
	cutoff := time.Date(2026, time.December, 13, 0, 0, 0, 0, time.UTC)
	var attached, verified bool
	for _, event := range events {
		if event.WorkID != w.ID || event.To != "verifying" {
			continue
		}
		when, err := parseLifecycleTS(event.TS)
		if err != nil {
			return err
		}
		if !when.Before(cutoff) {
			continue
		}
		for _, ref := range event.Attached {
			attached = attached || ref == r.CandidateArtifactRef
			verified = verified || stringIn(w.VerificationIDs, ref)
		}
	}
	if !attached || !verified {
		return fmt.Errorf("historical publication requires the candidate and verification recorded before %s", cutoff.Format(time.DateOnly))
	}
	for _, sha := range []string{r.ExpectedBaseSHA, r.CandidateTipSHA} {
		marker, err := runLandingGitOutput(r.RepoPath, "ls-tree", sha, "--", "go.mod")
		if err != nil {
			return err
		}
		if marker != "" {
			return fmt.Errorf("historical publication is unavailable for root Go modules including Compound")
		}
	}
	origin, err := runLandingGitOutput(r.RepoPath, "config", "--get", "remote.origin.url")
	if err != nil || origin == "" {
		return fmt.Errorf("historical publication requires a configured origin")
	}
	main := r.PublicationSHA
	if main == "" {
		main, err = runLandingGitOutput(r.RepoPath, "rev-parse", "--verify", historicalMainRef+"^{commit}")
		if err != nil {
			return err
		}
	}
	contained, err := landingIsAncestor(r.RepoPath, r.CandidateTipSHA, main)
	if err != nil {
		return err
	}
	if !contained {
		return fmt.Errorf("origin/main does not contain candidate %s", r.CandidateTipSHA)
	}
	if r.PublicationMode == "required" {
		r.PublicationSHA = main
		r.CandidateContainedInPublication = true
	}
	r.ProofHeadSHA = main
	r.ProofVerificationRef = historicalPublicationPrefix + main
	r.Status = "landed"
	if !r.validHistoricalPublication() {
		return fmt.Errorf("incomplete historical publication evidence")
	}
	r.NextAction = "historical delivery verified on origin/main without a new test run"
	if !r.CandidateContainedInTarget {
		r.NextAction += "; local main is behind the published candidate"
	}
	return nil
}

func (r LandCheckReport) allowsLaggingTarget() bool {
	return r.TargetAncestorOfCandidate && r.TargetBranchRef == "refs/heads/main" && r.PublicationMode == "required" && r.PublicationRef == historicalMainRef
}

func (r LandCheckReport) validHistoricalPublication() bool {
	return envelope.ValidFullGitObjectID(r.ProofHeadSHA) && r.Status == "landed" &&
		r.ProofVerificationRef == historicalPublicationPrefix+r.ProofHeadSHA && r.CandidateExists && r.ExpectedBaseExists &&
		r.ExpectedBaseAncestorOfCandidate && r.CandidateTipSHA != r.ExpectedBaseSHA &&
		(r.CandidateContainedInTarget || r.allowsLaggingTarget()) &&
		(r.PublicationMode == "local_only" || (r.PublicationMode == "required" && r.PublicationRef == historicalMainRef &&
			r.CandidateContainedInPublication && r.PublicationSHA == r.ProofHeadSHA))
}

func (r LandCheckReport) publicationExpectation() (string, string) {
	if r.validHistoricalPublication() {
		return historicalMainRef, r.ProofHeadSHA
	}
	if r.PublicationMode == "required" {
		return r.PublicationRef, r.PublicationSHA
	}
	return "", ""
}
