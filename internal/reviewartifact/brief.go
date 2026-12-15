package reviewartifact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DecisionBriefSchemaVersion = "compound.decision_brief.v0.1"

type DecisionBrief struct {
	SchemaVersion  string                      `json:"schema_version"`
	Headline       string                      `json:"headline"`
	WhatThisIs     string                      `json:"what_this_is,omitempty"`
	Findings       []DecisionBriefFinding      `json:"findings"`
	Options        []DecisionBriefOption       `json:"options,omitempty"`
	Recommendation DecisionBriefRecommendation `json:"recommendation"`
	PreparedBy     string                      `json:"prepared_by"`
	PreparedAt     string                      `json:"prepared_at,omitempty"`
	ProposeOnly    bool                        `json:"propose_only"`
}

type DecisionBriefFinding struct {
	Finding     string `json:"finding"`
	EvidenceRef string `json:"evidence_ref"`
}

type DecisionBriefOption struct {
	Value              string   `json:"value"`
	Label              string   `json:"label"`
	ConsequenceApprove string   `json:"consequence_approve,omitempty"`
	ConsequenceHold    string   `json:"consequence_hold,omitempty"`
	CommandArgv        []string `json:"command_argv,omitempty"`
}

type DecisionBriefRecommendation struct {
	Option     string  `json:"option,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	Rationale  string  `json:"rationale,omitempty"`
}

func ParseDecisionBrief(raw []byte) (*DecisionBrief, []string) {
	var brief DecisionBrief
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&brief); err != nil {
		return nil, []string{fmt.Sprintf("decision brief invalid (unknown field or malformed schema): %s", err.Error())}
	}
	var warnings []string
	if strings.TrimSpace(brief.SchemaVersion) != DecisionBriefSchemaVersion {
		warnings = append(warnings, fmt.Sprintf("decision brief schema_version must be %q", DecisionBriefSchemaVersion))
	}
	if strings.TrimSpace(brief.Headline) == "" {
		warnings = append(warnings, "decision brief headline is required")
	}
	if len(brief.Findings) == 0 {
		warnings = append(warnings, "decision brief findings must include at least one finding")
	}
	for i, finding := range brief.Findings {
		if strings.TrimSpace(finding.EvidenceRef) == "" {
			warnings = append(warnings, fmt.Sprintf("decision brief finding %d missing required evidence_ref", i))
		}
	}
	if strings.TrimSpace(brief.PreparedBy) == "" {
		warnings = append(warnings, "decision brief prepared_by is required")
	}
	if len(warnings) > 0 {
		return nil, warnings
	}
	return &brief, nil
}

func DecisionBriefSidecarName(id string) string {
	return id + ".brief.json"
}

func DecisionBriefWritePath(itemJSONPath, itemID string) string {
	return filepath.Join(filepath.Dir(itemJSONPath), DecisionBriefSidecarName(itemID))
}

func loadDecisionBriefSidecar(dir, stem string) (*DecisionBrief, []string, error) {
	path := filepath.Join(dir, DecisionBriefSidecarName(stem))
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	brief, warnings := ParseDecisionBrief(data)
	return brief, warnings, nil
}

func DecisionBriefJSONSchema() map[string]any {
	return map[string]any{
		"$id":                  DecisionBriefSchemaVersion,
		"type":                 "object",
		"required":             []string{"schema_version", "headline", "findings", "recommendation", "prepared_by", "propose_only"},
		"additionalProperties": false,
		"properties": map[string]any{
			"schema_version": map[string]any{"type": "string", "const": DecisionBriefSchemaVersion},
			"headline":       map[string]any{"type": "string", "description": "one-line plain-language headline for the operator card"},
			"what_this_is":   map[string]any{"type": "string", "description": "1-2 sentences translating the underlying artifact"},
			"findings": map[string]any{
				"type":     "array",
				"minItems": 1,
				"items": map[string]any{
					"type":                 "object",
					"required":             []string{"finding", "evidence_ref"},
					"additionalProperties": false,
					"properties": map[string]any{
						"finding":      map[string]any{"type": "string"},
						"evidence_ref": map[string]any{"type": "string", "description": "REQUIRED on every finding"},
					},
				},
			},
			"options": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"required":             []string{"value", "label"},
					"additionalProperties": false,
					"properties": map[string]any{
						"value":               map[string]any{"type": "string"},
						"label":               map[string]any{"type": "string"},
						"consequence_approve": map[string]any{"type": "string"},
						"consequence_hold":    map[string]any{"type": "string"},
						"command_argv": map[string]any{
							"type":        []string{"array", "null"},
							"items":       map[string]any{"type": "string"},
							"description": "copy/display material only — never wired into /api/decision/execute in this slice",
						},
					},
				},
			},
			"recommendation": map[string]any{
				"type":                 "object",
				"required":             []string{"option", "confidence", "rationale"},
				"additionalProperties": false,
				"properties": map[string]any{
					"option":     map[string]any{"type": "string"},
					"confidence": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
					"rationale":  map[string]any{"type": "string"},
				},
			},
			"prepared_by":  map[string]any{"type": "string", "description": "REQUIRED — lane/actor provenance, e.g. codex, claude_code, switchback_api"},
			"prepared_at":  map[string]any{"type": "string", "format": "date-time"},
			"propose_only": map[string]any{"type": "boolean", "const": true, "description": "always true — a brief never mutates status/band/adjudication"},
		},
	}
}

var DecisionBriefProposeOnlyWarnings = []string{
	"propose-only: writing this file never changes the artifact's status or band, and this brief is never counted as a review or adjudication.",
	"strict schema: any field outside this schema (e.g. status, band) makes the whole brief invalid; it is dropped with a warning, not merged.",
	"options[].command_argv is copy/display material only in this slice — it is never wired into /api/decision/execute; execution stays with the existing decision-registry allowlist.",
}
