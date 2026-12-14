package envelope

import "strings"

type ExecutionSelection struct {
	LaunchProfileID       string `json:"launch_profile_id"`
	LaunchProfileRevision string `json:"launch_profile_revision,omitempty"`
	Harness               string `json:"harness"`
	ProviderRoute         string `json:"provider_route,omitempty"`
	RequestedModelID      string `json:"requested_model_id,omitempty"`
	RequestedEffort       string `json:"requested_effort,omitempty"`
	Source                string `json:"source"`
	Revision              int    `json:"revision"`
	SelectedBy            string `json:"selected_by"`
	SelectedAt            string `json:"selected_at"`
}

var ExecutionSelectionSources = []string{"explicit", "project_default", "system_default"}

func validateExecutionSelection(v *verr, sel ExecutionSelection) {
	v.req("execution_selection.launch_profile_id", sel.LaunchProfileID)
	v.req("execution_selection.harness", sel.Harness)
	v.enum("execution_selection.source", sel.Source, ExecutionSelectionSources, true)
	if sel.Revision < 1 {
		v.addf("execution_selection.revision must be >= 1, got %d", sel.Revision)
	}
	v.req("execution_selection.selected_by", sel.SelectedBy)
	v.req("execution_selection.selected_at", sel.SelectedAt)
	if strings.TrimSpace(sel.LaunchProfileRevision) != "" && !strings.HasPrefix(sel.LaunchProfileRevision, "sha256:") {
		v.addf("execution_selection.launch_profile_revision must be sha256:<hex> when set, got %q", sel.LaunchProfileRevision)
	}
}

func (s ExecutionSelection) Validate() error {
	v := &verr{}
	validateExecutionSelection(v, s)
	return v.result("execution_selection")
}
