package authority

import (
	"compound/internal/authority/gitrepository"
	"encoding/json"
	"fmt"
	"path/filepath"
)

// RecordCompletedRetirementClosure adds a separate, immutable decision. The apply
// reader never enumerates this file. An identical retry returns the original path.
func RecordCompletedRetirementClosure(home string, d gitrepository.RetirementDelivery, evidenceRef, reviewer, rationale, bindingActor string) (string, error) {
	subject := d.ClosureSubject(evidenceRef)
	if bindingActor == "" {
		bindingActor = d.Plan.OwnerProof.LeaseHolder
	}
	review := gitrepository.RetirementClosureReview{Status: "authorization_recorded", BindingActor: bindingActor, SchemaVersion: gitrepository.RetirementClosureReviewSchema, RetirementClosureSubject: subject, Decision: "authorize_completed_retirement_closure", ReviewedBy: reviewer, Rationale: rationale}
	if err := review.Validate(subject); err != nil {
		return "", err
	}
	path, err := d.ClosureReviewPath(home)
	if err != nil {
		return "", err
	}
	body, err := json.MarshalIndent(review, "", "  ")
	if err != nil {
		return "", err
	}
	if len(body)+1 > 1<<20 {
		return "", fmt.Errorf("closure review exceeds metadata bound")
	}
	return writeExclusiveWorktreeRetirementArtifact(filepath.Dir(path), filepath.Base(path), append(body, '\n'))
}
