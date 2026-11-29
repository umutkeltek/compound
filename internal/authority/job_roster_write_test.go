package authority

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJobRosterAuthorityWaitsForProvenanceAndRecovers(t *testing.T) {
	homePath := t.TempDir()
	now := time.Now().UTC()
	source := filepath.Join(t.TempDir(), "jobs.json")
	writeJobRosterTransactionFixture(t, source, `{"jobs":[{"job_id":"job_1","name":"first","enabled":true}]}`)
	if _, err := ImportJobRoster(homePath, source, now); err != nil {
		t.Fatal(err)
	}
	path := JobRosterAuthorityPath(homePath)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	marker := JobRosterSourceAuthorityPath(homePath)
	saved := marker + ".saved"
	if err := os.Rename(marker, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	writeJobRosterTransactionFixture(t, source, `{"jobs":[{"job_id":"job_1","name":"renamed","enabled":true}]}`)
	if _, err := ImportJobRoster(homePath, source, now.Add(time.Second)); err == nil {
		t.Fatal("source marker write failure was hidden")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, before) {
		t.Fatalf("failed provenance publication changed current roster: %q, %v", current, err)
	}
	if _, err := os.Stat(pendingJobRosterWritePath(homePath)); err != nil {
		t.Fatalf("missing resumable authority publication: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, marker); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportJobRoster(homePath, source, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	final, err := LoadJobRosterAuthority(homePath)
	if err != nil || len(final.Jobs) != 1 || final.Jobs[0].Name != "renamed" {
		t.Fatalf("failed publication did not recover: %+v, %v", final, err)
	}
	records, err := LoadJobRosterSourceAuthority(homePath)
	if err != nil || len(records) != 2 || records[1].SourceRevision != final.SourceRevision {
		t.Fatalf("retry did not establish one matching provenance row: %+v, %v", records, err)
	}
}

func TestJobRosterConcurrentImportsPreserveTokenOverlay(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), "new-home")
	now := time.Now().UTC()
	source := filepath.Join(t.TempDir(), "jobs.json")
	usage := filepath.Join(t.TempDir(), "usage.json")
	writeJobRosterTransactionFixture(t, source, `{"jobs":[{"job_id":"job_1","name":"first","enabled":true}]}`)
	writeJobRosterTransactionFixture(t, usage, `{"metric":"fixture_tokens","sessions_count":3,"jobs":[{"job_id":"job_1","name":"first","enabled":true,"total_tokens":500,"risk_class":"high_token_agent_job"}]}`)
	start := make(chan struct{})
	finished := make(chan error, 2)
	go func() {
		<-start
		_, err := ImportJobRoster(homePath, source, now)
		finished <- err
	}()
	go func() {
		<-start
		_, err := ImportJobTokenGovernance(homePath, usage, now)
		finished <- err
	}()
	close(start)
	for range 2 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	final, err := LoadJobRosterAuthority(homePath)
	if err != nil || len(final.Jobs) != 1 || final.SourcePath != source || final.TokenUsageSourcePath != usage ||
		final.TokenSessionsCount != 3 || final.Jobs[0].TotalTokens != 500 {
		t.Fatalf("a concurrent writer lost independent authority: %+v, %v", final, err)
	}
	records, err := LoadJobRosterSourceAuthority(homePath)
	if err != nil || len(records) != 2 {
		t.Fatalf("missing source markers: %+v, %v", records, err)
	}
}

func writeJobRosterTransactionFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestJobRosterFirstImportsValidateSourceBeforeCreatingHome(t *testing.T) {
	root := t.TempDir()
	homePath := filepath.Join(root, "new-home")
	source := filepath.Join(root, "source.json")
	now := time.Now().UTC()
	writeJobRosterTransactionFixture(t, source, `{"jobs":true}`)
	if _, err := ImportJobRoster(homePath, source, now); err == nil {
		t.Fatal("invalid first roster import succeeded")
	}
	writeJobRosterTransactionFixture(t, source, `{"sessions_count":"invalid","jobs":[]}`)
	if _, err := ImportJobTokenGovernance(homePath, source, now); err == nil {
		t.Fatal("invalid first token import succeeded")
	}
	if _, err := os.Stat(homePath); !os.IsNotExist(err) {
		t.Fatalf("invalid first import created a home: %v", err)
	}
	writeJobRosterTransactionFixture(t, source, `{"metric":"tokens","sessions_count":2,"jobs":[{"name":"worker","enabled":true}]}`)
	if _, err := ImportJobTokenGovernance(homePath, source, now); err != nil {
		t.Fatal(err)
	}
	roster, err := LoadJobRosterAuthority(homePath)
	if err != nil || roster.TokenSessionsCount != 2 || len(roster.Jobs) != 1 {
		t.Fatalf("first token import: %+v, %v", roster, err)
	}
}

func TestJobRosterImportRejectsReplacedSource(t *testing.T) {
	homePath := t.TempDir()
	path := filepath.Join(t.TempDir(), "source.json")
	before := []byte(`{"jobs":[{"name":"before"}]}`)
	writeJobRosterTransactionFixture(t, path, `{"jobs":[{"name":"after"}]}`)
	_, err := withJobRosterImport(homePath, path, before, func() (bool, error) {
		t.Fatal("stale source reached publication")
		return false, nil
	})
	if err == nil {
		t.Fatal("source replacement was accepted")
	}
	if _, err := os.Stat(JobRosterAuthorityPath(homePath)); !os.IsNotExist(err) {
		t.Fatalf("unexpected roster publication: %v", err)
	}
}
