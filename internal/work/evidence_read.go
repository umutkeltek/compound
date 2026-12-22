package work

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/home"
)

func (s *Store) ListIntegrity() ([]envelope.WorkEnvelope, []string, error) {
	return s.list(false)
}

func (s *Store) ArchivedWorksSince(ctx context.Context, since time.Time) ([]envelope.WorkEnvelope, []string, error) {
	entries, _, err := home.LoadOperationalArchiveIndexOfKind(s.home, "work")
	if err != nil {
		return nil, nil, err
	}
	var out []envelope.WorkEnvelope
	var warnings []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		archivedAt, err := time.Parse(time.RFC3339, entry.CreatedAt)
		if err != nil || archivedAt.Before(since) || !strings.HasPrefix(entry.OriginalPath, "work/work/") {
			continue
		}
		var w envelope.WorkEnvelope
		if err := s.readJSON(filepath.Join(s.home, filepath.FromSlash(entry.ArchivePath)), &w); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s unreadable: %s", entry.OriginalPath, err.Error()))
			continue
		}
		out = append(out, w)
	}
	return out, warnings, nil
}
