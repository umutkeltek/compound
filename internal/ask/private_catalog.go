package ask

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// PrivateCatalogFile is the optional private catalog overlay, relative to the
// Compound home: the person's own question families whose answers live in
// their private tools and files. Its entries join the matcher only. `compound
// ask --list` and the help never print them, and ask never runs them: their
// line is printed for the caller to run.
const PrivateCatalogFile = "config/ask-catalog.yaml"

// PrivateCatalogSchemaVersion names its shape: the public entry shape, under
// a schema of its own.
const PrivateCatalogSchemaVersion = "compound.ask_private_catalog.v0.1"

// PrivateEntryPrefix opens every private entry id, so a private entry can
// never take a public one's place and is plain to see in a miss log.
const PrivateEntryPrefix = "private."

const maxPrivateCatalogRead = 256 << 10

// WithHomeEntries returns c plus the valid entries of the home's private
// catalog. A missing file is the normal state and returns c unchanged; a
// broken file or entry is reported in problems and skipped, never fatal.
func WithHomeEntries(c Catalog, homePath string) (Catalog, []string) {
	if strings.TrimSpace(homePath) == "" {
		return c, nil
	}
	f, err := os.Open(filepath.Join(homePath, filepath.FromSlash(PrivateCatalogFile)))
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, []string{PrivateCatalogFile + ": " + err.Error()}
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return c, []string{PrivateCatalogFile + ": not a regular file"}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPrivateCatalogRead))
	if err != nil {
		return c, []string{PrivateCatalogFile + ": " + err.Error()}
	}
	var private Catalog
	if err := yaml.Unmarshal(data, &private); err != nil {
		return c, []string{PrivateCatalogFile + ": " + err.Error()}
	}
	if private.SchemaVersion != PrivateCatalogSchemaVersion {
		return c, []string{fmt.Sprintf("%s: schema_version %q, want %q", PrivateCatalogFile, private.SchemaVersion, PrivateCatalogSchemaVersion)}
	}
	merged := Catalog{SchemaVersion: c.SchemaVersion, Entries: append([]Entry(nil), c.Entries...)}
	seen := map[string]bool{}
	for _, e := range c.Entries {
		seen[e.ID] = true
	}
	var problems []string
	for _, e := range private.Entries {
		if err := validatePrivateEntry(e, seen); err != nil {
			problems = append(problems, PrivateCatalogFile+": "+err.Error())
			continue
		}
		seen[e.ID] = true
		merged.Entries = append(merged.Entries, e)
	}
	return merged, problems
}

func validatePrivateEntry(e Entry, seen map[string]bool) error {
	switch {
	case !strings.HasPrefix(e.ID, PrivateEntryPrefix) || len(e.ID) == len(PrivateEntryPrefix):
		return fmt.Errorf("entry %q: id must start with %q", e.ID, PrivateEntryPrefix)
	case seen[e.ID]:
		return fmt.Errorf("duplicate entry %q", e.ID)
	case strings.TrimSpace(e.Command) == "" || strings.TrimSpace(e.Line) == "":
		return fmt.Errorf("entry %q has no command or line", e.ID)
	case e.Run:
		return fmt.Errorf("entry %q: a private entry is never run; set run: false", e.ID)
	case len(e.Questions) < 2 || len(e.Questions) > 5:
		return fmt.Errorf("entry %q has %d example questions, want 2 to 5", e.ID, len(e.Questions))
	case strings.TrimSpace(e.Summary) == "":
		return fmt.Errorf("entry %q has no summary", e.ID)
	}
	slots := 0
	for _, arg := range strings.Fields(e.Line) {
		if strings.HasPrefix(arg, "{") {
			if _, ok := slotKinds[arg]; !ok {
				return fmt.Errorf("entry %q has unknown slot %q", e.ID, arg)
			}
			slots++
		}
	}
	if slots > 1 {
		return fmt.Errorf("entry %q has %d slots, want at most one", e.ID, slots)
	}
	return nil
}
