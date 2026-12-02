package finding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func isKnowledgeMarker(marker os.DirEntry) bool {
	return marker.Type().IsRegular() && findingIDForm.MatchString(marker.Name())
}

func publishPendingKnowledge(homePath string, f Finding) error {
	row := KnowledgeEntryOf(f)
	row.Edge = f.Knowledge == nil
	row.Supersedes = strings.TrimSpace(row.Supersedes)
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	return publishKnowledgeFile(knowledgeMarkerPath(homePath, row.ID), raw)
}

func loadPendingKnowledge(ctx context.Context, homePath string, cat FacetCatalog, seen map[string]bool) ([]KnowledgeEntry, error) {
	if ctx.Err() != nil {
		return nil, nil
	}
	markers, err := os.ReadDir(knowledgePendingDir(homePath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []KnowledgeEntry
	for _, marker := range markers {
		if ctx.Err() != nil {
			return nil, nil
		}
		id := marker.Name()
		if !isKnowledgeMarker(marker) || seen[id] {
			continue
		}
		raw, present, err := readRegularCappedContext(ctx, knowledgeMarkerPath(homePath, id), id, knowledgeLineMaxBytes, false)
		if err != nil || !present || len(raw) == 0 {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte(id)) {
			if row, ok := loadPublishedKnowledge(ctx, homePath, id, cat); ok {
				rows = append(rows, row)
			}
			continue
		}
		var row KnowledgeEntry
		if json.Unmarshal(raw, &row) != nil || row.ID != id || indexEntryProblem(&row, cat) != "" {
			continue
		}
		info, err := os.Lstat(filepath.Join(homePath, Subdir, id+".json"))
		if err == nil && info.Mode().IsRegular() {
			rows = append(rows, row)
		}
	}
	return rows, nil
}
