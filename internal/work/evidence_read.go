package work

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"compound/internal/envelope"
	"compound/internal/home"
)

func (s *Store) ListIntegrity() ([]envelope.WorkEnvelope, []string, error) {
	return s.listActiveWorks(8)
}

func (s *Store) listActiveWorks(workers int) ([]envelope.WorkEnvelope, []string, error) {
	dir := filepath.Join(s.home, "work/work")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	type read struct {
		item    envelope.WorkEnvelope
		warning string
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			files = append(files, entry.Name())
		}
	}
	reads := make([]read, len(files))
	load := func(index int) {
		name := files[index]
		if err := s.readJSON(filepath.Join(dir, name), &reads[index].item); err != nil {
			reads[index].warning = fmt.Sprintf("work/work/%s unreadable: %s", name, err)
		}
	}
	if workers == 1 {
		for i := range files {
			load(i)
		}
	} else {
		var group sync.WaitGroup
		for offset := range min(workers, len(files)) {
			group.Go(func() {
				for i := offset; i < len(files); i += workers {
					load(i)
				}
			})
		}
		group.Wait()
	}
	var out []envelope.WorkEnvelope
	var warnings []string
	for _, result := range reads {
		if result.warning != "" {
			warnings = append(warnings, result.warning)
		} else {
			out = append(out, result.item)
		}
	}
	return out, warnings, nil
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
