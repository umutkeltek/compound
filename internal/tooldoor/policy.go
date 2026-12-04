package tooldoor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	PolicySchema                = "compound.tool-door.policy.v1"
	PolicyAuthorityRef          = "compound://registries/tool-door-policy"
	PolicySourceAuthoritySchema = "compound.tool-door.policy-source-authority.v1"
	policyFile                  = "tool-door-policy.json"
	policySourceAuthorityFile   = "tool-door-policy-source-authority.ndjson"
	DefaultMaxCalls             = 40
	DefaultRunTimeout           = 60 * time.Second
	MaxRunTimeout               = 5 * time.Minute
	MaxActCallTimeout           = 30 * time.Minute
	DefaultMaxOutputBytes       = 64 << 10
	maxPolicyBytes              = 1 << 20
)

type Policy struct {
	Schema   string       `json:"schema"`
	ReadOnly []ReadEntry  `json:"read_only"`
	Act      []ActEntry   `json:"act,omitempty"`
	Limits   PolicyLimits `json:"limits,omitempty"`
}

type ActEntry struct {
	Server         string   `json:"server"`
	Tools          []string `json:"tools"`
	Except         []string `json:"except,omitempty"`
	MutationClass  string   `json:"mutation_class"`
	Capability     string   `json:"capability"`
	Reversibility  string   `json:"reversibility,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	DestinationArg string   `json:"destination_arg,omitempty"`
	DestinationPre string   `json:"destination_prefix,omitempty"`
	BlastRadius    string   `json:"blast_radius,omitempty"`
	Reason         string   `json:"reason"`
}

type CallDecision struct {
	Kind   string    `json:"kind"`
	Reason string    `json:"reason"`
	Act    *ActEntry `json:"act,omitempty"`
}

type ReadEntry struct {
	Server string   `json:"server"`
	Tools  []string `json:"tools"`
	Except []string `json:"except,omitempty"`
	Reason string   `json:"reason"`
}

type PolicyLimits struct {
	MaxCalls       int `json:"max_calls,omitempty"`
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	MaxOutputBytes int `json:"max_output_bytes,omitempty"`
}

type Decision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

type LoadedPolicy struct {
	Policy   Policy
	Revision string
	Present  bool
}

type PolicySourceAuthorityRecord struct {
	SchemaVersion    string `json:"schema_version"`
	CreatedAt        string `json:"created_at"`
	SourcePath       string `json:"source_path"`
	SourceRevision   string `json:"source_revision"`
	AuthorityRef     string `json:"authority_ref"`
	PreviousRevision string `json:"previous_revision,omitempty"`
	EntryCount       int    `json:"entry_count"`
	ActCount         int    `json:"act_count"`
	Rollback         string `json:"rollback"`
}

func PolicyPath(homePath string) string {
	return filepath.Join(homePath, "registries", policyFile)
}

func PolicySourceAuthorityPath(homePath string) string {
	return filepath.Join(homePath, "registries", policySourceAuthorityFile)
}

func ParsePolicy(data []byte) (Policy, error) {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var policy Policy
	if err := decoder.Decode(&policy); err != nil {
		return Policy{}, fmt.Errorf("parse tool door policy: %w", err)
	}
	if err := ValidatePolicy(policy); err != nil {
		return Policy{}, err
	}
	return policy, nil
}

func ValidatePolicy(policy Policy) error {
	if policy.Schema != PolicySchema {
		return fmt.Errorf("tool door policy schema %q, want %q", policy.Schema, PolicySchema)
	}
	for i, entry := range policy.ReadOnly {
		if !ValidName(entry.Server) {
			return fmt.Errorf("read_only[%d]: invalid server %q", i, entry.Server)
		}
		if len(entry.Tools) == 0 {
			return fmt.Errorf("read_only[%d] %s: tools required", i, entry.Server)
		}
		if strings.TrimSpace(entry.Reason) == "" {
			return fmt.Errorf("read_only[%d] %s: reason required", i, entry.Server)
		}
		for _, pattern := range append(append([]string{}, entry.Tools...), entry.Except...) {
			if err := validPattern(pattern); err != nil {
				return fmt.Errorf("read_only[%d] %s: %w", i, entry.Server, err)
			}
		}
	}
	for i, entry := range policy.Act {
		if err := validateAct(entry); err != nil {
			return fmt.Errorf("act[%d] %s: %w", i, entry.Server, err)
		}
	}
	if policy.Limits.MaxCalls < 0 || policy.Limits.TimeoutSeconds < 0 || policy.Limits.MaxOutputBytes < 0 {
		return errors.New("limits must not be negative")
	}
	if time.Duration(policy.Limits.TimeoutSeconds)*time.Second > MaxRunTimeout {
		return fmt.Errorf("limits.timeout_seconds above %d", int(MaxRunTimeout.Seconds()))
	}
	return nil
}

var (
	actClasses          = map[string]bool{"local_reversible": true, "external_side_effect": true, "public": true, "destructive": true, "financial": true}
	actReversibility    = map[string]bool{"": true, "easy": true, "moderate": true, "hard": true, "irreversible": true}
	capabilityPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,127}$`)
	oneDestinationRadii = map[string]radiusDestination{"one_search_console_property": {arg: "site_url", prefix: "gsc-property:"}}
	argNamePattern      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

type radiusDestination struct {
	arg, prefix string
}

func validateAct(entry ActEntry) error {
	if !ValidName(entry.Server) {
		return fmt.Errorf("invalid server %q", entry.Server)
	}
	if len(entry.Tools) == 0 {
		return errors.New("tools required")
	}
	if strings.TrimSpace(entry.Reason) == "" {
		return errors.New("reason required")
	}
	if !actClasses[entry.MutationClass] {
		return fmt.Errorf("mutation_class %q is not one of local_reversible, external_side_effect, public, destructive, financial", entry.MutationClass)
	}
	if !capabilityPattern.MatchString(entry.Capability) {
		return fmt.Errorf("capability %q must name the policy capability a standing grant covers", entry.Capability)
	}
	if !actReversibility[entry.Reversibility] {
		return fmt.Errorf("reversibility %q is not one of easy, moderate, hard, irreversible", entry.Reversibility)
	}
	if entry.DestinationArg != "" && !argNamePattern.MatchString(entry.DestinationArg) {
		return fmt.Errorf("destination_arg %q is not an argument name", entry.DestinationArg)
	}
	if strings.ContainsAny(entry.DestinationPre, " \t\n") || len(entry.DestinationPre) > 64 || (entry.DestinationPre != "" && entry.DestinationArg == "") {
		return errors.New("destination_prefix needs destination_arg and no spaces, at most 64 characters")
	}
	if entry.BlastRadius != "" {
		want, known := oneDestinationRadii[entry.BlastRadius]
		if !known || entry.DestinationArg != want.arg || entry.DestinationPre != want.prefix || entry.MutationClass != "external_side_effect" {
			return fmt.Errorf("blast_radius %q: only one_search_console_property, with destination_arg site_url and destination_prefix gsc-property:, on an external_side_effect entry", entry.BlastRadius)
		}
		for _, tool := range entry.Tools {
			if strings.ContainsAny(tool, "*?") {
				return fmt.Errorf("blast_radius needs exact tool names, not %q", tool)
			}
		}
	}
	if entry.TimeoutSeconds < 0 || time.Duration(entry.TimeoutSeconds)*time.Second > MaxActCallTimeout {
		return fmt.Errorf("timeout_seconds must be between 0 and %d", int(MaxActCallTimeout.Seconds()))
	}
	for _, pattern := range append(append([]string{}, entry.Tools...), entry.Except...) {
		if pattern == "*" {
			continue
		}
		if err := validPattern(pattern); err != nil {
			return err
		}
	}
	return nil
}

func (p Policy) DecideCall(server, tool string) CallDecision {
	read := p.Decide(server, tool)
	if read.Allowed {
		return CallDecision{Kind: "read", Reason: read.Reason}
	}
	for i := range p.Act {
		entry := p.Act[i]
		if entry.Server != server || matchAny(entry.Except, tool) {
			continue
		}
		if matchAny(entry.Tools, tool) {
			return CallDecision{Kind: "act", Reason: entry.Reason, Act: &entry}
		}
	}
	return CallDecision{Kind: "refused", Reason: "not in the read-only or act list of the tool door policy"}
}

func validPattern(pattern string) error {
	if pattern == "" || strings.ContainsAny(pattern, "/[]\\") {
		return fmt.Errorf("invalid tool pattern %q", pattern)
	}
	if pattern == "*" {
		return fmt.Errorf("tool pattern %q would allow every tool of the server; list read tools by name or prefix", pattern)
	}
	if _, err := path.Match(pattern, "probe"); err != nil {
		return fmt.Errorf("invalid tool pattern %q: %w", pattern, err)
	}
	return nil
}

func (p Policy) Decide(server, tool string) Decision {
	for _, entry := range p.ReadOnly {
		if entry.Server != server {
			continue
		}
		if matchAny(entry.Except, tool) {
			return Decision{Allowed: false, Reason: "excluded from the read-only list of " + server}
		}
		if matchAny(entry.Tools, tool) {
			return Decision{Allowed: true, Reason: entry.Reason}
		}
	}
	return Decision{Allowed: false, Reason: "not in the read-only list; tools that change things need governed work"}
}

func matchAny(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if ok, _ := path.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

func (p Policy) MaxCalls() int {
	if p.Limits.MaxCalls > 0 {
		return p.Limits.MaxCalls
	}
	return DefaultMaxCalls
}

func (p Policy) RunTimeout() time.Duration {
	if p.Limits.TimeoutSeconds > 0 {
		return time.Duration(p.Limits.TimeoutSeconds) * time.Second
	}
	return DefaultRunTimeout
}

func (p Policy) MaxOutputBytes() int {
	if p.Limits.MaxOutputBytes > 0 {
		return p.Limits.MaxOutputBytes
	}
	return DefaultMaxOutputBytes
}

func LoadPolicy(homePath string) (LoadedPolicy, error) {
	data, err := os.ReadFile(PolicyPath(homePath))
	if errors.Is(err, os.ErrNotExist) {
		return LoadedPolicy{Policy: Policy{Schema: PolicySchema}}, nil
	}
	if err != nil {
		return LoadedPolicy{}, err
	}
	policy, err := ParsePolicy(data)
	if err != nil {
		return LoadedPolicy{}, err
	}
	return LoadedPolicy{Policy: policy, Revision: digest(data), Present: true}, nil
}

func ImportPolicy(homePath, sourcePath string, now time.Time) (PolicySourceAuthorityRecord, error) {
	if strings.TrimSpace(homePath) == "" {
		return PolicySourceAuthorityRecord{}, errors.New("COMPOUND_HOME required")
	}
	absolute, err := filepath.Abs(sourcePath)
	if err != nil {
		return PolicySourceAuthorityRecord{}, err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return PolicySourceAuthorityRecord{}, err
	}
	if info.Size() > maxPolicyBytes {
		return PolicySourceAuthorityRecord{}, fmt.Errorf("policy file above %d bytes", maxPolicyBytes)
	}
	data, err := os.ReadFile(absolute)
	if err != nil {
		return PolicySourceAuthorityRecord{}, err
	}
	policy, err := ParsePolicy(data)
	if err != nil {
		return PolicySourceAuthorityRecord{}, err
	}
	previous, err := LoadPolicy(homePath)
	if err != nil {
		return PolicySourceAuthorityRecord{}, fmt.Errorf("current policy unreadable, refusing to replace it: %w", err)
	}
	record := PolicySourceAuthorityRecord{
		SchemaVersion:    PolicySourceAuthoritySchema,
		CreatedAt:        now.UTC().Format(time.RFC3339),
		SourcePath:       absolute,
		SourceRevision:   digest(data),
		AuthorityRef:     PolicyAuthorityRef,
		PreviousRevision: previous.Revision,
		EntryCount:       len(policy.ReadOnly),
		ActCount:         len(policy.Act),
		Rollback:         "re-import the previous source file, or remove registries/" + policyFile + " to refuse every tool",
	}
	if err := writeFileAtomic(PolicyPath(homePath), data); err != nil {
		return PolicySourceAuthorityRecord{}, err
	}
	if err := appendJSONLine(PolicySourceAuthorityPath(homePath), record); err != nil {
		return PolicySourceAuthorityRecord{}, err
	}
	return record, nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func appendJSONLine(path string, value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
