package tooldoor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	RunRecordSchema = "compound.tool-door.run.v1"
	runsDir         = "runs"
)

type Door struct {
	HomePath string
	Catalog  Catalog
	Policy   LoadedPolicy
	Caller   Caller
	Sandbox  Sandbox
	Evaluate PolicyEvaluator
	Now      func() time.Time
}

type RunOptions struct {
	Script  string
	Timeout time.Duration
	Caller  string
}

type RunOutcome struct {
	RunID           string       `json:"run_id"`
	Output          string       `json:"output"`
	Errors          string       `json:"errors,omitempty"`
	ExitCode        int          `json:"exit_code"`
	TimedOut        bool         `json:"timed_out"`
	OutputTruncated bool         `json:"output_truncated"`
	Calls           []CallRecord `json:"calls"`
	RecordPath      string       `json:"record_path,omitempty"`
}

type RunRecord struct {
	Schema          string       `json:"schema"`
	RunID           string       `json:"run_id"`
	Caller          string       `json:"caller"`
	StartedAt       string       `json:"started_at"`
	EndedAt         string       `json:"ended_at"`
	ScriptSHA256    string       `json:"script_sha256"`
	ScriptBytes     int          `json:"script_bytes"`
	ExitCode        int          `json:"exit_code"`
	TimedOut        bool         `json:"timed_out"`
	OutputBytes     int          `json:"output_bytes"`
	OutputTruncated bool         `json:"output_truncated"`
	Refusal         string       `json:"refusal,omitempty"`
	PolicyRevision  string       `json:"policy_revision,omitempty"`
	CatalogRevision string       `json:"catalog_revision,omitempty"`
	Calls           []CallRecord `json:"calls"`
}

func OpenDoor(homePath string) (*Door, error) {
	catalog, err := LoadCatalog(homePath)
	if err != nil {
		return nil, err
	}
	policy, err := LoadPolicy(homePath)
	if err != nil {
		return nil, err
	}
	bins := ResolveBinaries()
	return &Door{
		HomePath: homePath,
		Catalog:  catalog,
		Policy:   policy,
		Caller:   PinnedMCPorter(homePath, bins.MCPorter),
		Sandbox:  DenoSandbox{Deno: bins.Deno, Profile: bins.Sandbox},
		Now:      time.Now,
	}, nil
}

func (d *Door) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Door) Run(ctx context.Context, opts RunOptions) (RunOutcome, error) {
	started := d.now()
	runID := newRunID(started)
	record := RunRecord{
		Schema:          RunRecordSchema,
		RunID:           runID,
		Caller:          opts.Caller,
		StartedAt:       started.UTC().Format(time.RFC3339Nano),
		ScriptSHA256:    digest([]byte(opts.Script)),
		ScriptBytes:     len(opts.Script),
		PolicyRevision:  d.Policy.Revision,
		CatalogRevision: d.Catalog.SourceRevision,
		Calls:           []CallRecord{},
	}
	finish := func(outcome RunOutcome, refusal error) (RunOutcome, error) {
		record.EndedAt = d.now().UTC().Format(time.RFC3339Nano)
		if refusal != nil {
			record.Refusal = refusal.Error()
			record.ExitCode = -1
		}
		path, err := d.appendRecord(record)
		if err != nil {
			return outcome, fmt.Errorf("record tool door run: %w", err)
		}
		outcome.RecordPath = path
		return outcome, refusal
	}
	if err := CheckScript(opts.Script); err != nil {
		return finish(RunOutcome{RunID: runID, ExitCode: -1}, err)
	}
	if !d.Policy.Present {
		return finish(RunOutcome{RunID: runID, ExitCode: -1}, errors.New("no read-only tool list imported: every tool is refused until `compound tools policy-import <file>` runs"))
	}
	gateway := &Gateway{Catalog: d.Catalog, Policy: d.Policy.Policy, Caller: d.Caller, MaxCalls: d.Policy.Policy.MaxCalls()}
	if err := gateway.Start(); err != nil {
		return finish(RunOutcome{RunID: runID, ExitCode: -1}, err)
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = d.Policy.Policy.RunTimeout()
	}
	result, runErr := d.Sandbox.Run(ctx, SandboxRequest{
		Script:         opts.Script,
		GatewayPort:    gateway.Port(),
		GatewayToken:   gateway.Token(),
		Timeout:        timeout,
		MaxOutputBytes: d.Policy.Policy.MaxOutputBytes(),
	})
	gateway.Close()
	calls := gateway.Records()
	record.Calls = calls
	if runErr != nil {
		return finish(RunOutcome{RunID: runID, ExitCode: -1, Calls: calls}, runErr)
	}
	record.ExitCode = result.ExitCode
	record.TimedOut = result.TimedOut
	record.OutputBytes = len(result.Stdout)
	record.OutputTruncated = result.StdoutTruncated
	return finish(RunOutcome{
		RunID:           runID,
		Output:          result.Stdout,
		Errors:          result.Stderr,
		ExitCode:        result.ExitCode,
		TimedOut:        result.TimedOut,
		OutputTruncated: result.StdoutTruncated,
		Calls:           calls,
	}, nil)
}

func (d *Door) appendRecord(record RunRecord) (string, error) {
	day := d.now().UTC().Format("2006-01-02")
	path := filepath.Join(DoorDir(d.HomePath), runsDir, day+".ndjson")
	if err := appendJSONLine(path, record); err != nil {
		return "", err
	}
	return path, nil
}

func newRunID(now time.Time) string {
	suffix := make([]byte, 4)
	rand.Read(suffix)
	return "tdr_" + now.UTC().Format("20060102T150405Z") + "_" + hex.EncodeToString(suffix)
}

func RecentRuns(homePath string, limit int) ([]RunRecord, error) {
	dir := filepath.Join(DoorDir(homePath), runsDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".ndjson") {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var runs []RunRecord
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			var record RunRecord
			if json.Unmarshal([]byte(lines[i]), &record) != nil {
				continue
			}
			runs = append(runs, record)
			if len(runs) >= limit {
				return runs, nil
			}
		}
	}
	return runs, nil
}
