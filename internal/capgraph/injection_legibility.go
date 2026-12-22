package capgraph

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
)

// InjectionLegibilitySchemaVersion tags the glanceable per-turn injection meter.
// It is the operator-legibility half of the memory-injection observation work
// (packet-memory-injection-observation): the full report (BuildInjectionObservationReport)
// answers the experiment's discriminator question, while this meter answers the
// operator's glanceable question -- "this turn, how much compound context was
// served, how much was excluded, and how much did it cost?" -- from the LATEST
// ContextPack and its rendered injection artifact alone.
const InjectionLegibilitySchemaVersion = "compound.memory_injection_legibility.v0.1"

// InjectionLegibility is one compact snapshot of what a turn's ContextPack
// injected. Every number is derived from the pack or its rendered injection
// artifact on disk; nothing is guessed.
type InjectionLegibility struct {
	SchemaVersion string `json:"schema_version"`
	PackID        string `json:"pack_id"`
	GeneratedAt   string `json:"generated_at"`

	ServedRefs        int `json:"served_refs"`         // len(Included)
	ServedSource      int `json:"served_source"`       // Included with SourceClass "source"
	ServedMemory      int `json:"served_memory"`       // len(ActiveMemory)
	ServedPositions   int `json:"served_positions"`    // len(ActivePositions)
	ServedOffers      int `json:"served_offers"`       // len(CapabilityOffers)
	ServedDecisions   int `json:"served_decisions"`    // len(ActiveDecisions)
	ExcludedRefs      int `json:"excluded_refs"`       // len(Excluded)
	ExcludedNoTask    int `json:"excluded_no_task"`    // excluded refs whose reason says "no task relevance"
	ExcludedAmbient   int `json:"excluded_ambient"`    // excluded refs whose reason says "out of scope"/"ambient"
	InjectionBytes    int `json:"injection_bytes"`     // bytes of the latest rendered injection .md
	InjectionBudgetKB int `json:"injection_budget_kb"` // harness injection budget in KB, 0 = unknown
}

// SourceClasses the pack uses for Included refs (envelope.SourceClasses).
const (
	injectionSourceClassSource  = "source"
	injectionSourceClassPrivate = "private_overlay"
)

// LatestInjectionLegibility reads the newest ContextPack under
// homePath/context/packs and its rendered injection artifact, and reduces both to
// the glanceable meter. Read-only and best-effort: a home that never oriented
// returns a zero-valued snapshot with PackID "" (never an error) so a caller can
// omit the beat cleanly; an unreadable pack is likewise "no meter" rather than a
// hard failure -- this is a glanceable surface, not a gate.
func LatestInjectionLegibility(homePath string) (InjectionLegibility, error) {
	packPath := latestContextPackPath(homePath)
	if packPath == "" {
		return injectionLegibility("", 0)
	}
	return injectionLegibility(packPath, latestInjectionBytes(homePath))
}

func LatestServedInjectionLegibility(homePath string) (InjectionLegibility, error) {
	packPath, bytes := latestServedPack(homePath)
	if packPath == "" {
		return LatestInjectionLegibility(homePath)
	}
	return injectionLegibility(packPath, bytes)
}

func injectionLegibility(packPath string, injectionBytes int) (InjectionLegibility, error) {
	out := InjectionLegibility{SchemaVersion: InjectionLegibilitySchemaVersion}
	if packPath == "" {
		return out, nil
	}
	data, err := os.ReadFile(packPath)
	if err != nil {
		return out, nil
	}
	var pack envelope.ContextPack
	if err := json.Unmarshal(data, &pack); err != nil {
		return out, nil
	}
	if pack.Validate() != nil {
		return out, nil
	}
	out.PackID = filepath.Base(packPath)
	out.GeneratedAt = pack.CreatedAt
	out.ServedRefs = len(pack.Included)
	out.ServedMemory = len(pack.ActiveMemory)
	out.ServedPositions = len(pack.ActivePositions)
	out.ServedOffers = len(pack.CapabilityOffers)
	out.ServedDecisions = len(pack.ActiveDecisions)
	out.ExcludedRefs = len(pack.Excluded)
	for _, inc := range pack.Included {
		switch inc.SourceClass {
		case injectionSourceClassSource, injectionSourceClassPrivate:
			out.ServedSource++
		}
	}
	for _, ex := range pack.Excluded {
		reason := ex.Reason
		switch {
		case strings.Contains(reason, "no task relevance"):
			out.ExcludedNoTask++
		case strings.Contains(reason, "out of scope"), strings.Contains(reason, "ambient"):
			out.ExcludedAmbient++
		}
	}
	out.InjectionBytes = injectionBytes
	return out, nil
}

func latestServedPack(homePath string) (string, int) {
	store, err := eventstore.Open(homePath)
	if err != nil {
		return "", 0
	}
	entries, err := store.Scan(eventstore.ScanOptions{Prefixes: []string{"hook_"}, RegularOnly: true, RecentSegments: 2})
	if err != nil {
		return "", 0
	}
	var best time.Time
	var path string
	var size int
	for _, entry := range entries {
		record, err := entry.Read()
		if err != nil {
			continue
		}
		var hook envelope.HookEvent
		if json.Unmarshal(record.Bytes, &hook) != nil || hook.IDs.ContextPackID == "" || filepath.Base(hook.IDs.ContextPackID) != hook.IDs.ContextPackID {
			continue
		}
		at, err := time.Parse(time.RFC3339, hook.CreatedAt)
		if err != nil || at.Before(best) {
			continue
		}
		info, err := os.Stat(filepath.Join(homePath, "context", "injections", entry.ID+".md"))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		packPath := filepath.Join(homePath, "context", "packs", hook.IDs.ContextPackID+".json")
		if _, err := os.Stat(packPath); err == nil {
			best, path, size = at, packPath, int(info.Size())
		}
	}
	return path, size
}

// latestContextPackPath returns the newest pack file under homePath/context/packs
// (by mtime), or "" when none exists.
func latestContextPackPath(homePath string) string {
	path, _ := newestArtifact(filepath.Join(homePath, "context", "packs"), "ctx_", ".json")
	return path
}

// latestInjectionBytes returns the byte size of the newest rendered injection
// artifact under homePath/context/injections (by mtime), or 0 when none exists.
// This is the actual served injection body the model received -- the glanceable
// "how much did this turn cost" number.
func latestInjectionBytes(homePath string) int {
	_, info := newestArtifact(filepath.Join(homePath, "context", "injections"), "hook_", ".md")
	if info == nil {
		return 0
	}
	return int(info.Size())
}

func newestArtifact(dir, prefix, suffix string) (string, os.FileInfo) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil
	}
	var best os.FileInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), suffix) {
			continue
		}
		info, err := entry.Info()
		if err == nil && (best == nil || info.ModTime().After(best.ModTime())) {
			best = info
		}
	}
	if best == nil {
		return "", nil
	}
	return filepath.Join(dir, best.Name()), best
}

// Glance is the one-line human render -- the operator-legibility surface. Example:
//
//	injection: 38 served (8 memory / 5 positions / 4 offers), 82 excluded (6 no-task), ~5.4KB
func (l InjectionLegibility) Glance() string {
	if l.PackID == "" {
		return "injection: no ContextPack observed yet"
	}
	var parts []string
	if l.ServedMemory > 0 {
		parts = append(parts, fmt.Sprintf("%d memory", l.ServedMemory))
	}
	if l.ServedPositions > 0 {
		parts = append(parts, fmt.Sprintf("%d positions", l.ServedPositions))
	}
	if l.ServedOffers > 0 {
		parts = append(parts, fmt.Sprintf("%d offers", l.ServedOffers))
	}
	served := fmt.Sprintf("%d served", l.ServedRefs)
	if len(parts) > 0 {
		served += " (" + strings.Join(parts, " / ") + ")"
	}
	excluded := ""
	if l.ExcludedRefs > 0 {
		excluded = fmt.Sprintf(", %d excluded", l.ExcludedRefs)
		if l.ExcludedNoTask > 0 {
			excluded += fmt.Sprintf(" (%d no-task)", l.ExcludedNoTask)
		}
	}
	bytes := "0KB"
	if l.InjectionBytes > 0 {
		bytes = fmt.Sprintf("~%dKB", (l.InjectionBytes+1023)/1024)
	}
	return fmt.Sprintf("injection: %s%s, %s", served, excluded, bytes)
}
