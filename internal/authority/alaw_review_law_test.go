package authority

import (
	"fmt"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/authority/gitrepository"
)

func alawSamples(t *testing.T, seed uint64, count int) (*rand.Rand, int) {
	t.Helper()
	if raw := os.Getenv("COMPOUND_LAW_N"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatalf("COMPOUND_LAW_N must be positive, got %q", raw)
		}
		count = n
	}
	t.Logf("seed=%d samples=%d", seed, count)
	return rand.New(rand.NewPCG(seed, 1)), count
}

func alawStoredBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			tree[name+"/"] = ""
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected stored entry %s: %s", name, entry.Type())
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tree[name] = string(body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestLaw_SourceControlReview_RefusalPreservesStoredBytes(t *testing.T) {
	rng, count := alawSamples(t, 6004646, 15)
	at := fixedSourceControlReviewTime
	for i := 0; i < count; i++ {
		home := t.TempDir()
		t.Setenv("COMPOUND_HOME", home)
		label := fmt.Sprintf("sample-%d-%x", i, rng.Uint64())
		gitRoot, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		snapshot := SourceControlSnapshot{
			RepoID: "repo:" + label, GitRoot: gitRoot, Head: fmt.Sprintf("%040x", rng.Uint64()),
			ChangedStateFingerprint: fmt.Sprintf("sha256:%064x", rng.Uint64()), Status: "dirty", ChangedPaths: 1, Unstaged: 1,
		}
		binding := SourceControlMutationBinding{
			ActionWorkID: "work_fixture", MutationInputHash: fmt.Sprintf("mutation-input:sha256:%064x", rng.Uint64()),
			Capability: "filesystem.write", Action: "write_file", MutationClass: "local_reversible",
			TargetPaths: []string{label}, ActionIntentIDs: []string{"act_fixture"},
		}
		plan, err := BuildSourceControlMutationReviewPlan(snapshot, binding.ActionWorkID, binding, at)
		if err != nil {
			t.Fatal(err)
		}
		paths, err := RecordSourceControlReviewPlan(home, plan)
		if err != nil {
			t.Fatal(err)
		}
		valid := SourceControlReview{
			SchemaVersion: SourceControlReviewSchemaVersion, ID: plan.ReviewDraft.ReviewID, PlanID: plan.ID, RepoID: plan.RepoID,
			Decision: "authorize_mutation", Rationale: label, ReviewedBy: "operator:fixture",
			Confidence: 1, EvidenceRefs: append([]string(nil), plan.EvidenceRefs...),
		}
		writeSourceControlReviewValue(t, paths.ReviewYAMLPath, valid)
		expected, err := SourceControlReviewSourceDigest(valid)
		if err != nil {
			t.Fatal(err)
		}

		candidate := valid
		path := paths.ReviewYAMLPath
		var digest []string
		switch i % 5 {
		case 0:
			candidate.Rationale += " amended"
			writeSourceControlReviewValue(t, path, candidate)
			digest = []string{expected}
		case 1:
			candidate.ID = "scr_" + label
		case 2:
			candidate.ReviewedBy = "codex:" + label
		case 3:
			candidate.EvidenceRefs = []string{"source:" + label}
		case 4:
			candidate.Confidence = []float64{math.NaN(), math.Inf(1), math.Nextafter(1, math.Inf(1))}[(i/5)%3]
		}
		before := alawStoredBytes(t, home)
		report, err := RecordSourceControlReview(home, candidate, path, at.Add(time.Minute), digest...)
		if err == nil || report.Status != "blocked" {
			t.Fatalf("sample %d variant=%d: expected refusal, status=%q err=%v", i, i%5, report.Status, err)
		}
		if after := alawStoredBytes(t, home); !reflect.DeepEqual(after, before) {
			t.Fatalf("sample %d variant=%d: refusal changed stored bytes", i, i%5)
		}
		found, err := FindRecordedSourceControlMutationReview(home, snapshot, binding)
		if err != nil || found != nil {
			t.Fatalf("sample %d variant=%d: refusal exposed authority: report=%v err=%v", i, i%5, found != nil, err)
		}

		writeSourceControlReviewValue(t, path, valid)
		if _, err := RecordSourceControlReview(home, valid, path, at.Add(time.Minute), expected); err != nil {
			t.Fatalf("sample %d: control review: %v", i, err)
		}
		found, err = FindRecordedSourceControlMutationReview(home, snapshot, binding)
		if err != nil || found == nil {
			t.Fatalf("sample %d: valid control review did not confer authority: err=%v", i, err)
		}
	}
}

func TestLaw_SourceControlTarget_CanonicalizationIsStable(t *testing.T) {
	root := t.TempDir()
	t.Setenv("COMPOUND_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	rng, count := alawSamples(t, 849033, 24)
	for i := 0; i < count; i++ {
		real := fmt.Sprintf("real-%x", rng.Uint64())
		link := fmt.Sprintf("alias-%d", i)
		if err := os.Mkdir(filepath.Join(root, real), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
		alawCheckImportedRoot(t, root, real, link)
		leaf := fmt.Sprintf("item-%x", rng.Uint64())
		if i%2 == 0 {
			if err := os.WriteFile(filepath.Join(root, real, leaf), []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			leaf = filepath.Join("future", leaf)
		}
		want := filepath.Join(root, real, leaf)
		separator := string(filepath.Separator)
		for _, spelling := range []string{want, filepath.Join(real, leaf), filepath.Join(root, link, leaf), link + separator + "." + separator + leaf} {
			got, err := CanonicalSourceControlMutationTarget(root, spelling)
			if err != nil || got != want {
				t.Fatalf("sample %d spelling=%q canonical=%q want=%q err=%v", i, spelling, got, want, err)
			}
			again, err := CanonicalSourceControlMutationTarget(root, got)
			if err != nil || again != got {
				t.Fatalf("sample %d second canonicalization=%q want=%q err=%v", i, again, got, err)
			}
		}
	}
}

func alawCheckImportedRoot(t *testing.T, root, real, link string) {
	t.Helper()
	want := filepath.Join(root, real)
	source := filepath.Join(root, "root-registry.json")
	for _, spelling := range []string{filepath.Join(root, link), want} {
		pathAuthority := PathAuthority{
			SchemaVersion: PathAuthoritySchemaVersion, EntityRef: "source:fixture",
			EntityKind: "repo", AuthoritativeSource: "fixture:registry",
			PathBindings: []PathBinding{{Path: spelling, Status: "active"}}, EvidenceRefs: []string{"fixture:source"},
		}
		writeJSON(t, source, pathAuthority)
		parsed, _, facts, _, err := ImportPathAuthority(source, nil)
		if err != nil || len(parsed.PathBindings) != 1 || parsed.PathBindings[0].Path != want || !hasCandidate(facts, "source:fixture", "current_path", want) {
			t.Fatalf("active binding %q did not resolve to %q: %v", spelling, want, err)
		}
		body := fmt.Sprintf(`{"version":1,"canonical_roots":{"fixture":{"path":%q,"status":"active"}}}`, spelling)
		if err := os.WriteFile(source, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		roots, _, facts, _, err := ImportOSPathRegistry(source, nil)
		if err != nil || len(roots) != 1 || len(roots[0].PathBindings) != 1 || roots[0].PathBindings[0].Path != want || !hasCandidate(facts, "source:fixture", "current_path", want) {
			t.Fatalf("active root %q did not resolve to %q: %v", spelling, want, err)
		}
	}
}

func TestLaw_RetirementReview_ReplayPreservesAuthorization(t *testing.T) {
	rng, count := alawSamples(t, 2923056, 3)
	for i := 0; i < count; i++ {
		home := t.TempDir()
		t.Setenv("COMPOUND_HOME", home)
		at := fixedSourceControlReviewTime.Add(time.Duration(rng.Int64N(int64(time.Hour))))
		label := fmt.Sprintf("fixture-%x", rng.Uint64())
		tip := fmt.Sprintf("%040x", rng.Uint64())
		plan := WorktreeRetirementPlan{
			SchemaVersion: WorktreeRetirementPlanSchemaVersion, CreatedAt: at.UTC().Format(time.RFC3339Nano),
			Status: "review_required", Eligible: true, RepoRoot: t.TempDir(), RepositoryFingerprint: fmt.Sprintf("%064x", rng.Uint64()),
			CandidateRef: "refs/heads/" + label, CandidateTip: tip, CandidateRelation: WorktreeCandidateContained,
			AuthorityRef: "refs/heads/main", AuthorityTip: tip, PublicationRef: "refs/remotes/example/main", PublicationTip: tip,
			OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(tip),
			RecoveryRefs: []string{"fixture:recovery:" + label}, EvidenceRefs: []string{"fixture:evidence:" + label},
		}
		plan.ID = gitrepository.WorktreeRetirementPlanID(plan)
		plan.PlanDigest = gitrepository.WorktreeRetirementPlanDigest(plan)
		dir := filepath.Join(home, "reviews", WorktreeRetirementReviewArea)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		planPath := filepath.Join(dir, plan.ID+".retirement.json")
		reviewPath := filepath.Join(dir, plan.ID+".retirement.review.yaml")
		writeRetirementJSON(t, planPath, plan)
		if err := os.WriteFile(reviewPath, []byte(RenderWorktreeRetirementReviewYAML(plan)), 0o600); err != nil {
			t.Fatal(err)
		}
		review, err := LoadWorktreeRetirementReview(reviewPath)
		if err != nil {
			t.Fatal(err)
		}
		review.Decision = "authorize_retirement"
		review.ReviewedBy = "operator:fixture"
		review.Rationale = label
		if i%2 != 0 {
			review.ReviewedAt = at.Format(time.RFC3339Nano)
		}
		report, err := RecordWorktreeRetirementReview(home, review, reviewPath, at)
		if err != nil {
			t.Fatalf("sample %d: record review: %v", i, err)
		}
		first := alawStoredBytes(t, home)
		later := at.Add(time.Second + time.Duration(rng.Int64N(int64(time.Hour))))
		replayed := review
		replayed.Rationale = "  " + review.Rationale + "\t"
		replayed.EvidenceRefs = append(append([]string(nil), review.EvidenceRefs...), review.EvidenceRefs[0])
		rng.Shuffle(len(replayed.EvidenceRefs), func(i, j int) {
			replayed.EvidenceRefs[i], replayed.EvidenceRefs[j] = replayed.EvidenceRefs[j], replayed.EvidenceRefs[i]
		})
		again, err := RecordWorktreeRetirementReview(home, replayed, reviewPath, later)
		if err != nil || !reflect.DeepEqual(again, report) || !reflect.DeepEqual(alawStoredBytes(t, home), first) {
			t.Fatalf("sample %d explicit timestamp=%t: replay changed authorization (first %q, replay %q): %v", i, review.ReviewedAt != "", report.ID, again.ID, err)
		}

		replayed.ReviewedAt = report.ReviewedAt
		replayed.Rationale += strings.Repeat(" changed", 1+rng.IntN(4))
		if _, err := RecordWorktreeRetirementReview(home, replayed, reviewPath, later); err == nil {
			t.Fatalf("sample %d: changed review replaced immutable authorization", i)
		}
		verified, err := ValidateAuthorizedWorktreeRetirement(planPath, report.ReviewPath)
		if err != nil || !reflect.DeepEqual(verified, report) || !reflect.DeepEqual(alawStoredBytes(t, home), first) {
			t.Fatalf("sample %d: conflicting retry changed authorization: %v", i, err)
		}
	}
}
