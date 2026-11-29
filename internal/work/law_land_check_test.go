package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"compound/internal/envelope"
)

type lawLandCheckFixture struct {
	work   envelope.WorkEnvelope
	report LandCheckReport
}

func lawGenerateLandCheck(c *lawCase, home string) lawLandCheckFixture {
	c.t.Helper()
	tip := c.hex(40)
	contract := envelope.GitDeliveryContract{
		TargetWorktreeRoot:    filepath.Join(home, "repo-"+c.token(1, 8)),
		RepositoryFingerprint: c.hex(64),
		TargetLocalRef:        "refs/heads/" + c.token(1, 10),
		ExpectedBaseSHA:       c.hex(40),
		PublicationMode:       c.pick("local_only", "required"),
	}
	if contract.PublicationMode == "required" {
		contract.PublicationRef = "refs/remotes/origin/" + c.token(1, 10)
	}
	var w envelope.WorkEnvelope
	w.ID = "work_law_" + c.token(4, 12)
	w.GitDelivery = &contract
	w.ArtifactIDs = []string{"note:" + c.token(1, 6), "commit:" + c.hex(40), "commit:" + tip}
	report := LandCheckReport{
		SchemaVersion:                   LandCheckSchemaVersion,
		GeneratedAt:                     "2026-0" + c.pick("1", "5", "9") + "-1" + c.pick("0", "4") + "T0" + c.pick("1", "7") + ":00:00.123456789Z",
		WorkID:                          w.ID,
		Status:                          c.pick("landed", "stale", "dirty", "missing_candidate"),
		RepoPath:                        contract.TargetWorktreeRoot,
		CandidateTipSHA:                 tip,
		CandidateArtifactRef:            "commit:" + tip,
		AttachedCandidateTipSHA:         tip,
		ExpectedBaseSHA:                 contract.ExpectedBaseSHA,
		RepositoryFingerprint:           contract.RepositoryFingerprint,
		TargetRef:                       c.pick("main", "trunk", contract.TargetLocalRef),
		TargetBranchRef:                 contract.TargetLocalRef,
		TargetSHA:                       c.hex(40),
		PublicationMode:                 contract.PublicationMode,
		PublicationRef:                  contract.PublicationRef,
		CandidateExists:                 c.coin(),
		ExpectedBaseExists:              c.coin(),
		CleanTarget:                     c.coin(),
		TargetBranchWorktree:            c.coin(),
		ExpectedBaseAncestorOfCandidate: c.coin(),
		TargetAncestorOfCandidate:       c.coin(),
		CandidateContainedInTarget:      true,
		NextAction:                      c.pick("", "compound work close "+w.ID),
	}
	if contract.PublicationMode == "required" {
		report.PublicationSHA = tip
		report.CandidateContainedInPublication = true
	}
	if err := sealLandCheckReport(&report); err != nil {
		c.fatalf("seal generated land-check: %v", err)
	}
	report.Recorded = true
	report.EvidenceRef = landCheckEvidencePrefix + report.ID
	report.ProofPath = filepath.Join(home, "work", "land-checks", report.ID+".json")
	if err := validateRecordedLandCheck(w, report.EvidenceRef, report.ID, report.ProofPath, report); err != nil {
		c.fatalf("generator produced a land-check its own work refuses: %v", err)
	}
	return lawLandCheckFixture{work: w, report: report}
}

func lawMutateField(c *lawCase, value reflect.Value) {
	switch value.Kind() {
	case reflect.Bool:
		value.SetBool(!value.Bool())
	case reflect.String:
		current := value.String()
		next := current
		for next == current {
			next = c.pick(current+"x", "", c.token(1, 12), c.hex(40), "  "+current)
		}
		value.SetString(next)
	default:
		c.fatalf("land-check field kind %s has no mutation; extend the generator", value.Kind())
	}
}

func TestLaw_LandCheckProof_AnyChangedFieldIsRefused(t *testing.T) {
	c := lawStart(t)
	home := t.TempDir()
	fieldCount := reflect.TypeOf(LandCheckReport{}).NumField()
	for i := 0; i < c.iterations(40); i++ {
		fixture := lawGenerateLandCheck(c, home)
		for field := 0; field < fieldCount; field++ {
			tampered := fixture.report
			lawMutateField(c, reflect.ValueOf(&tampered).Elem().Field(field))
			name := reflect.TypeOf(tampered).Field(field).Name
			if err := validateRecordedLandCheck(fixture.work, fixture.report.EvidenceRef, fixture.report.ID, fixture.report.ProofPath, tampered); err == nil {
				c.fatalf("land-check with changed field %s was accepted as recorded proof: original=%+v tampered=%+v", name, fixture.report, tampered)
			}
		}
		for _, name := range []string{"WorkID", "RepoPath", "CandidateTipSHA", "CandidateArtifactRef", "AttachedCandidateTipSHA", "ExpectedBaseSHA", "RepositoryFingerprint", "TargetBranchRef", "PublicationMode", "PublicationRef"} {
			resealed := fixture.report
			lawMutateField(c, reflect.ValueOf(&resealed).Elem().FieldByName(name))
			if err := sealLandCheckReport(&resealed); err != nil {
				c.fatalf("reseal: %v", err)
			}
			resealed.EvidenceRef = landCheckEvidencePrefix + resealed.ID
			resealed.ProofPath = filepath.Join(home, "work", "land-checks", resealed.ID+".json")
			if err := validateRecordedLandCheck(fixture.work, resealed.EvidenceRef, resealed.ID, resealed.ProofPath, resealed); err == nil {
				c.fatalf("land-check honestly resealed with %s no longer bound to its work was accepted: %s=%v", name, name, reflect.ValueOf(resealed).FieldByName(name))
			}
		}
		for _, schema := range []string{LegacyLandCheckSchemaVersion, PreviousLandCheckSchemaVersion, "compound.work_land_check.v" + c.token(1, 3)} {
			resealed := fixture.report
			resealed.SchemaVersion = schema
			if err := sealLandCheckReport(&resealed); err != nil {
				c.fatalf("reseal: %v", err)
			}
			resealed.EvidenceRef = landCheckEvidencePrefix + resealed.ID
			resealed.ProofPath = filepath.Join(home, "work", "land-checks", resealed.ID+".json")
			if err := validateRecordedLandCheck(fixture.work, resealed.EvidenceRef, resealed.ID, resealed.ProofPath, resealed); err == nil {
				c.fatalf("land-check honestly sealed under non-current schema %q was accepted", schema)
			}
		}
	}
}

func TestLaw_LandCheckRecord_RetryIsNoOpAndTamperedCollisionChangesNothing(t *testing.T) {
	c := lawStart(t)
	home := t.TempDir()
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	fieldCount := reflect.TypeOf(LandCheckReport{}).NumField()
	for i := 0; i < c.iterations(20); i++ {
		fixture := lawGenerateLandCheck(c, home)
		first := fixture.report
		if err := store.recordLandCheck(&first); err != nil {
			c.fatalf("first record: %v", err)
		}
		before := lawTreeDigest(t, home)
		retry := fixture.report
		if err := store.recordLandCheck(&retry); err != nil {
			c.fatalf("retrying an identical land-check record must be a no-op, got %v", err)
		}
		if diff := lawTreeDiff(before, lawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("identical retry changed stored bytes: %v", diff)
		}
		stored := first
		field := c.rng.IntN(fieldCount)
		lawMutateField(c, reflect.ValueOf(&stored).Elem().Field(field))
		data, err := json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(first.ProofPath, data, 0o644); err != nil {
			t.Fatal(err)
		}
		tamperedTree := lawTreeDigest(t, home)
		again := fixture.report
		if err := store.recordLandCheck(&again); err == nil {
			c.fatalf("recording over a stored proof whose field %s was changed must refuse", reflect.TypeOf(stored).Field(field).Name)
		}
		if diff := lawTreeDiff(tamperedTree, lawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("refused record changed stored bytes: %v", diff)
		}
	}
}
