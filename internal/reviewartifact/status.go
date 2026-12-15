package reviewartifact

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var terminalStatuses = map[string]bool{
	"ok":                     true,
	"applied":                true,
	"resolved":               true,
	"accepted":               true,
	"recorded":               true,
	"candidate_recorded":     true,
	"authorization_recorded": true,
	"completed":              true,
}

func TerminalStatus(status string) bool {
	return terminalStatuses[strings.TrimSpace(status)]
}

func TerminalStatuses() []string {
	out := make([]string, 0, len(terminalStatuses))
	for status := range terminalStatuses {
		out = append(out, status)
	}
	sort.Strings(out)
	return out
}

type OwnerResult struct {
	ID     string
	Status string
	Path   string
}

func ownerTerminalResult(dir, stem string) (*OwnerResult, error) {
	path := filepath.Join(dir, stem+".result.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var payload struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, nil
	}
	if !TerminalStatus(payload.Status) {
		return nil, nil
	}
	return &OwnerResult{ID: strings.TrimSpace(payload.ID), Status: strings.TrimSpace(payload.Status), Path: path}, nil
}
