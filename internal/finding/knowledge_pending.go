package finding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
	file, err := os.OpenFile(knowledgeMarkerPath(homePath, row.ID), os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return errors.Join(err, file.Close())
	}
	if !info.Mode().IsRegular() {
		return errors.Join(fmt.Errorf("knowledge marker %s is not a regular file", row.ID), file.Close())
	}
	_, writeErr := file.Write(append(raw, '\n'))
	return errors.Join(writeErr, file.Close())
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
		raw, present, err := readRegularCappedContext(ctx, knowledgeMarkerPath(homePath, id), id, knowledgeLineMaxBytes+int64(len(id)+2), false)
		if err != nil || !present || len(raw) == 0 {
			continue
		}
		line, rest, _ := bytes.Cut(raw, []byte("\n"))
		legacy := bytes.Equal(line, []byte(id))
		if legacy {
			line, _, _ = bytes.Cut(rest, []byte("\n"))
		}
		var row KnowledgeEntry
		if json.Unmarshal(line, &row) != nil || row.ID != id || indexEntryProblem(&row, cat) != "" {
			if legacy {
				if entry, ok := loadPublishedKnowledge(ctx, homePath, id, cat); ok {
					rows = append(rows, entry)
				}
			}
			continue
		}
		info, err := os.Lstat(filepath.Join(homePath, Subdir, id+".json"))
		if err == nil && info.Mode().IsRegular() {
			rows = append(rows, row)
		}
	}
	return rows, nil
}
