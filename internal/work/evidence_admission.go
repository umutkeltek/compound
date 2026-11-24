package work

import (
	"fmt"
	"strings"
)

// EvidenceAdmission is the fact gate for one release, price-dependent route,
// or outcome move. A nil gate leaves every other admit-plan caller open.
// present and explicit absent both admit a release fact. Anything else names
// the missing fact and does not open work.
type EvidenceAdmission struct {
	Move             string `json:"move,omitempty"`
	VersionID        string `json:"version_id,omitempty"`
	VersionIDState   string `json:"version_id_state,omitempty"`
	BuildID          string `json:"build_id,omitempty"`
	BuildIDState     string `json:"build_id_state,omitempty"`
	ReleaseType      string `json:"release_type,omitempty"`
	ReleaseTypeState string `json:"release_type_state,omitempty"`
	DependsOnPrice   bool   `json:"depends_on_price,omitempty"`
	CostPriced       int    `json:"cost_priced,omitempty"`
	CostMatched      int    `json:"cost_matched,omitempty"`
	Window           string `json:"window,omitempty"`
	WindowMature     *bool  `json:"window_mature,omitempty"`
}

// DecideEvidenceAdmission reports why a gated move cannot be admitted.
// A nil gate is open. Full price coverage is priced == matched and matched > 0,
// the same split the route-cost mean uses.
func DecideEvidenceAdmission(gate *EvidenceAdmission) error {
	if gate == nil {
		return nil
	}
	switch strings.TrimSpace(gate.Move) {
	case "release":
		return releaseAdmissionError(gate)
	case "route":
		return routeAdmissionError(gate)
	case "outcome":
		return outcomeAdmissionError(gate)
	default:
		return fmt.Errorf("evidence admission move %q is unknown", gate.Move)
	}
}

func releaseAdmissionError(gate *EvidenceAdmission) error {
	var missing []string
	for _, fact := range []struct {
		name  string
		state string
		value string
	}{
		{"version_id", gate.VersionIDState, gate.VersionID},
		{"build_id", gate.BuildIDState, gate.BuildID},
		{"release_type", gate.ReleaseTypeState, gate.ReleaseType},
	} {
		switch fact.state {
		case "present":
			if strings.TrimSpace(fact.value) == "" {
				missing = append(missing, fact.name+" is present without a value")
			}
		case "absent":
		default:
			missing = append(missing, fact.name+" is missing")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("release move refused: %s", strings.Join(missing, "; "))
}

func routeAdmissionError(gate *EvidenceAdmission) error {
	if !gate.DependsOnPrice {
		return nil
	}
	if gate.CostMatched > 0 && gate.CostPriced == gate.CostMatched {
		return nil
	}
	return fmt.Errorf("route move is unpriced (%d/%d)", gate.CostPriced, gate.CostMatched)
}

func outcomeAdmissionError(gate *EvidenceAdmission) error {
	if gate.WindowMature != nil && *gate.WindowMature {
		return nil
	}
	window := strings.TrimSpace(gate.Window)
	if window == "" {
		window = "undeclared"
	}
	return fmt.Errorf("outcome move is awaiting_window (%s)", window)
}

func cloneEvidenceAdmission(gate *EvidenceAdmission) *EvidenceAdmission {
	if gate == nil {
		return nil
	}
	out := *gate
	if gate.WindowMature != nil {
		mature := *gate.WindowMature
		out.WindowMature = &mature
	}
	return &out
}
