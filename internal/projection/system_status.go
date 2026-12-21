package projection

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/authority"
	"compound/internal/routeevidence"
	"compound/internal/work"
)

const (
	SystemStatusSchemaVersion = "compound.system_status_projection.v0.1"
	SystemStatusProjectionRef = "compound://projections/system-status"

	workbenchSourceRef = "compound://workbench"

	capabilityGraphSourceRef = "compound://registries/capability-graph"

	productFeedbackSourceRef = "compound://ledger/product-feedback"
)

type SystemStatusProjection struct {
	SchemaVersion string               `json:"schema_version"`
	ProjectionRef string               `json:"projection_ref"`
	GeneratedAt   string               `json:"generated_at"`
	Verdict       string               `json:"verdict"`
	SourceRefs    []string             `json:"source_refs"`
	Sections      SystemStatusSections `json:"sections"`
}

type SystemStatusSections struct {
	Workbench     SystemStatusWorkbench  `json:"workbench"`
	JobRoster     SystemStatusJobRoster  `json:"job_roster"`
	RouteEvidence SystemStatusRoute      `json:"route_evidence"`
	Product       SystemStatusProduct    `json:"product_authority"`
	Capability    SystemStatusCapability `json:"capability_authority"`
}

const (
	sectionStatusOK          = "ok"
	sectionStatusMissing     = "missing"
	sectionStatusUnavailable = "unavailable"
)

type SystemStatusWorkbench struct {
	SourceRef   string `json:"source_ref"`
	Status      string `json:"status"`
	Installed   bool   `json:"installed"`
	Total       int    `json:"total"`
	Open        int    `json:"open"`
	Terminal    int    `json:"terminal"`
	NeedsClaim  int    `json:"needs_claim"`
	NeedsReview int    `json:"needs_review"`
	InProgress  int    `json:"in_progress"`
}

type SystemStatusJobRoster struct {
	ObservedAt       string `json:"observed_at,omitempty"`
	SourceRef        string `json:"source_ref"`
	Status           string `json:"status"`
	Installed        bool   `json:"installed"`
	JobCount         int    `json:"job_count"`
	EnabledCount     int    `json:"enabled_count"`
	RecentRunCount   int    `json:"recent_run_count"`
	ErrorCount       int    `json:"error_count"`
	ActiveErrorCount int    `json:"active_error_count"`
}

type SystemStatusRoute struct {
	SourceRef                   string `json:"source_ref"`
	Status                      string `json:"status"`
	Installed                   bool   `json:"installed"`
	RouteEvidenceCount          int    `json:"route_evidence_count"`
	ProviderLedgerEvidenceCount int    `json:"provider_ledger_evidence_count"`
	TokenUsageRows              int    `json:"token_usage_rows"`
	TotalTokens                 int    `json:"total_tokens"`
}

type SystemStatusProduct struct {
	SourceRef    string `json:"source_ref"`
	Status       string `json:"status"`
	Installed    bool   `json:"installed"`
	ProductCount int    `json:"product_count"`
	SignalCount  int    `json:"signal_count"`
	ReviewCount  int    `json:"review_count"`
}

type SystemStatusCapability struct {
	SourceRef string `json:"source_ref"`
	Status    string `json:"status"`
	Installed bool   `json:"installed"`
	NodeCount int    `json:"node_count"`
	EdgeCount int    `json:"edge_count"`
}

func BuildSystemStatus(homePath string, now time.Time) (SystemStatusProjection, error) {
	if now.IsZero() {
		now = time.Now()
	}
	proj := SystemStatusProjection{
		SchemaVersion: SystemStatusSchemaVersion,
		ProjectionRef: SystemStatusProjectionRef,
		GeneratedAt:   now.UTC().Format(time.RFC3339),
		Sections: SystemStatusSections{
			Workbench:     SystemStatusWorkbench{SourceRef: workbenchSourceRef, Status: sectionStatusMissing},
			JobRoster:     SystemStatusJobRoster{SourceRef: authority.JobRosterAuthorityRef, Status: sectionStatusMissing},
			RouteEvidence: SystemStatusRoute{SourceRef: routeevidence.RouteEvidenceAuthorityRef, Status: sectionStatusMissing},
			Product:       SystemStatusProduct{SourceRef: productFeedbackSourceRef, Status: sectionStatusMissing},
			Capability:    SystemStatusCapability{SourceRef: capabilityGraphSourceRef, Status: sectionStatusMissing},
		},
	}

	foldWorkbench(homePath, now, &proj.Sections.Workbench)
	foldJobRoster(homePath, now, &proj.Sections.JobRoster)
	foldRouteEvidence(homePath, &proj.Sections.RouteEvidence)
	foldProduct(homePath, &proj.Sections.Product)
	foldCapability(homePath, &proj.Sections.Capability)

	proj.SourceRefs = []string{
		proj.Sections.Workbench.SourceRef,
		proj.Sections.JobRoster.SourceRef,
		proj.Sections.RouteEvidence.SourceRef,
		proj.Sections.Product.SourceRef,
		proj.Sections.Capability.SourceRef,
	}
	sort.Strings(proj.SourceRefs)
	proj.Verdict = systemStatusVerdict(proj.Sections)
	return proj, nil
}

func foldWorkbench(homePath string, now time.Time, out *SystemStatusWorkbench) {
	store, err := work.Open(homePath)
	if err != nil {
		out.Status = sectionStatusUnavailable
		return
	}
	report, err := store.Workbench(now, work.WorkbenchOptions{})
	if err != nil {
		out.Status = sectionStatusUnavailable
		return
	}
	out.Status = sectionStatusOK
	out.Installed = true
	out.Total = report.Counts.Total
	out.Open = report.Counts.Open
	out.Terminal = report.Counts.Terminal
	out.NeedsClaim = report.Counts.NeedsClaim
	out.NeedsReview = report.Counts.NeedsReview
	out.InProgress = report.Counts.InProgress
}

func foldJobRoster(homePath string, now time.Time, out *SystemStatusJobRoster) {
	roster, err := authority.LoadJobRosterAuthority(homePath)
	if err != nil {
		if os.IsNotExist(err) {
			out.Status = sectionStatusMissing
			return
		}
		out.Status = sectionStatusUnavailable
		return
	}
	out.Status = sectionStatusOK
	out.Installed = true
	out.ObservedAt = roster.GeneratedAt
	if t, err := time.Parse(time.RFC3339, roster.GeneratedAt); err != nil || now.Sub(t) > 24*time.Hour || t.After(now.Add(5*time.Minute)) {
		out.Status = "stale"
	}
	out.JobCount = roster.JobCount
	out.EnabledCount = roster.EnabledCount
	out.RecentRunCount = roster.RecentRunCount
	out.ErrorCount = roster.ErrorCount
	out.ActiveErrorCount = roster.ActiveErrorCount
}

func foldRouteEvidence(homePath string, out *SystemStatusRoute) {
	report, err := routeevidence.LoadAuthority(homePath, 0)
	if err != nil {
		out.Status = sectionStatusUnavailable
		return
	}
	if report.Installed {
		out.Status = sectionStatusOK
	} else {
		out.Status = sectionStatusMissing
	}
	out.Installed = report.Installed
	out.RouteEvidenceCount = report.RouteEvidenceCount
	out.ProviderLedgerEvidenceCount = report.ProviderLedgerEvidenceCount
	out.TokenUsageRows = report.TokenUsageRows
	out.TotalTokens = report.TotalTokens
}

func foldProduct(homePath string, out *SystemStatusProduct) {
	signalsPath := filepath.Join(homePath, "ledger", "product-signals.jsonl")
	if _, err := os.Stat(signalsPath); err != nil {
		out.Status = sectionStatusMissing
		return
	}
	out.Status = sectionStatusOK
	out.Installed = true
	out.SignalCount = countJSONLLines(signalsPath)
	out.ReviewCount = countJSONLLines(filepath.Join(homePath, "ledger", "product-reviews.jsonl"))
	out.ProductCount = distinctProductIDs(signalsPath)
}

func distinctProductIDs(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			ProductID string `json:"product_id"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		if id := strings.TrimSpace(row.ProductID); id != "" {
			seen[id] = true
		}
	}
	return len(seen)
}

func foldCapability(homePath string, out *SystemStatusCapability) {
	nodesPath := filepath.Join(homePath, "registries", "capability-nodes.jsonl")
	edgesPath := filepath.Join(homePath, "registries", "capability-edges.jsonl")
	if _, err := os.Stat(nodesPath); err != nil {
		out.Status = sectionStatusMissing
		return
	}
	out.Status = sectionStatusOK
	out.Installed = true
	out.NodeCount = countJSONLLines(nodesPath)
	out.EdgeCount = countJSONLLines(edgesPath)
}

func systemStatusVerdict(s SystemStatusSections) string {
	if s.JobRoster.Status == "stale" || s.JobRoster.Status == sectionStatusUnavailable || s.JobRoster.ActiveErrorCount > 0 ||
		s.Workbench.NeedsClaim > 0 ||
		s.Workbench.NeedsReview > 0 {
		return "attention"
	}
	return "ok"
}
