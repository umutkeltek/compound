package authority

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"compound/internal/home"
)

const jobRosterWriteSchema = "compound.job_roster_pending_write.v0.1"

type jobRosterWrite struct {
	SchemaVersion string                         `json:"schema_version"`
	BeforeHash    string                         `json:"before_hash"`
	Authority     []byte                         `json:"authority"`
	Source        JobRosterSourceAuthorityRecord `json:"source_authority"`
}

func withJobRosterImport[T any](homePath, sourcePath string, source []byte, update func() (T, error)) (T, error) {
	var zero T
	if err := os.MkdirAll(homePath, 0o700); err != nil {
		return zero, err
	}
	return withJobRosterWrite(homePath, func() (T, error) {
		current, err := os.ReadFile(sourcePath)
		if err != nil {
			return zero, err
		}
		if !bytes.Equal(current, source) {
			return zero, fmt.Errorf("job roster import source %s changed before publication", sourcePath)
		}
		return update()
	})
}

func withJobRosterWrite[T any](homePath string, update func() (T, error)) (T, error) {
	var result T
	if strings.TrimSpace(homePath) == "" {
		return result, errors.New("COMPOUND_HOME required")
	}
	err := home.WithHomeMutationGuard(homePath, func(*home.HomeMutationGuard) error {
		if err := recoverJobRosterWrite(homePath); err != nil {
			return err
		}
		var err error
		result, err = update()
		return err
	})
	return result, err
}

func pendingJobRosterWritePath(homePath string) string {
	return filepath.Join(filepath.Dir(JobRosterAuthorityPath(homePath)), "job-roster.pending.json")
}

func commitJobRosterWrite(homePath string, authority JobRosterAuthority, source JobRosterSourceAuthorityRecord) error {
	before, err := readOptionalJobRosterFile(JobRosterAuthorityPath(homePath))
	if err != nil {
		return err
	}
	body, err := json.MarshalIndent(authority, "", "  ")
	if err != nil {
		return err
	}
	pending := jobRosterWrite{
		SchemaVersion: jobRosterWriteSchema,
		BeforeHash:    digestBytes(before),
		Authority:     append(body, '\n'),
		Source:        source,
	}
	journal, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	if err := home.WriteFileAtomic(pendingJobRosterWritePath(homePath), journal, 0o600); err != nil {
		return err
	}
	return publishJobRosterWrite(homePath, pending)
}

func recoverJobRosterWrite(homePath string) error {
	body, err := os.ReadFile(pendingJobRosterWritePath(homePath))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var pending jobRosterWrite
	if err := json.Unmarshal(body, &pending); err != nil {
		return err
	}
	return publishJobRosterWrite(homePath, pending)
}

func publishJobRosterWrite(homePath string, pending jobRosterWrite) error {
	if pending.SchemaVersion != jobRosterWriteSchema || pending.Source.SchemaVersion != JobRosterSourceAuthoritySchema ||
		pending.Source.AuthorityRef != JobRosterAuthorityRef || pending.Source.ID == "" || !json.Valid(pending.Authority) {
		return errors.New("invalid pending job roster publication")
	}
	var authority JobRosterAuthority
	if err := json.Unmarshal(pending.Authority, &authority); err != nil {
		return err
	}
	if authority.SchemaVersion != JobRosterAuthoritySchema || authority.AuthorityRef != JobRosterAuthorityRef {
		return errors.New("pending job roster publication lacks canonical authority identity")
	}
	source := pending.Source
	switch source.ImportedVia {
	case jobRosterImportedVia:
		if source.SourceRevision != authority.SourceRevision || source.SourcePath != authority.SourcePath {
			return errors.New("pending job roster source does not bind the roster revision")
		}
	case jobTokenImportedVia:
		if source.SourceRevision != authority.TokenUsageSourceRevision || source.SourcePath != authority.TokenUsageSourcePath {
			return errors.New("pending job token source does not bind the roster overlay")
		}
	case jobRosterProbeRefreshedVia:
		if source.CreatedAt != authority.ProbeRefreshedAt {
			return errors.New("pending probe record does not bind the roster observation")
		}
	default:
		return errors.New("pending job roster publication has an unknown source owner")
	}
	path := JobRosterAuthorityPath(homePath)
	current, err := readOptionalJobRosterFile(path)
	if err != nil {
		return err
	}
	if digestBytes(current) != pending.BeforeHash && !bytes.Equal(current, pending.Authority) {
		return errors.New("job roster changed while a source-linked authority write was pending")
	}
	if err := appendJobRosterSourceAuthority(homePath, pending.Source); err != nil {
		return fmt.Errorf("record job roster provenance: %w", err)
	}
	if err := home.WriteFileAtomic(path, pending.Authority, 0o644); err != nil {
		return fmt.Errorf("publish source-linked job roster: %w", err)
	}
	if err := os.Remove(pendingJobRosterWritePath(homePath)); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func appendJobRosterSourceAuthority(homePath string, rec JobRosterSourceAuthorityRecord) error {
	existing, err := LoadJobRosterSourceAuthority(homePath)
	if err != nil {
		return err
	}
	path := JobRosterSourceAuthorityPath(homePath)
	body, err := readOptionalJobRosterFile(path)
	if err != nil {
		return err
	}
	for _, old := range existing {
		if old.ID == rec.ID {
			return home.WriteFileAtomic(path, body, 0o644)
		}
	}
	row, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if len(body) > 0 && body[len(body)-1] != '\n' {
		body = append(body, '\n')
	}
	body = append(body, row...)
	return home.WriteFileAtomic(path, append(body, '\n'), 0o644)
}

func readOptionalJobRosterFile(path string) ([]byte, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return body, err
}

func preserveJobTokenOverlay(next *JobRosterAuthority, prior JobRosterAuthority) {
	if prior.TokenUsageSourceRevision == "" {
		return
	}
	next.TokenUsageSourcePath = prior.TokenUsageSourcePath
	next.TokenUsageSourceRevision = prior.TokenUsageSourceRevision
	next.TokenMetric = prior.TokenMetric
	next.TokenSessionsCount = prior.TokenSessionsCount
	byKey := make(map[string]JobSummary, len(prior.Jobs)*2)
	for _, job := range prior.Jobs {
		if job.JobID != "" {
			byKey["id:"+job.JobID] = job
		}
		byKey["name:"+job.Name] = job
	}
	for i := range next.Jobs {
		job := &next.Jobs[i]
		old, found := byKey["id:"+job.JobID]
		if !found {
			old, found = byKey["name:"+job.Name]
		}
		if found {
			mergeJobTokenFields(job, old)
		}
		if job.Enabled && !job.NoAgent {
			next.EnabledAgentCount++
			if job.RiskClass == "high_token_agent_job" {
				next.HighTokenEnabledCount++
				next.TokenRiskJobs = append(next.TokenRiskJobs, *job)
			}
		}
	}
}
