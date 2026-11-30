// Package ask is the front door for plain questions: `compound ask
// "<question>"` matches the question against a catalog of example questions,
// one or more entries per CLI command, and answers with the command that holds
// the answer, a short answer when that command is safe to run, and how fresh
// the answer is.
//
// Slice 1 is deterministic: a catalog and a token-overlap matcher, no model
// call. The catalog is public data (catalog.yaml). Names of the person's own
// apps and machines are private, so they never appear in it: they are read at
// run time from the Compound home (product registry, inventory snapshot, door
// map, and an optional private names file). A question the catalog cannot
// answer is a miss; misses are appended to observed/ask-misses.ndjson so a
// later pass can learn from them.
package ask

import (
	_ "embed"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// CatalogSchemaVersion names the catalog file shape.
const CatalogSchemaVersion = "compound.ask_catalog.v0.1"

//go:embed catalog.yaml
var embeddedCatalog []byte

// Catalog is every entry the matcher can choose from.
type Catalog struct {
	SchemaVersion string  `yaml:"schema_version" json:"schema_version"`
	Entries       []Entry `yaml:"entries" json:"entries"`
}

// Entry is one question family and the command that answers it.
type Entry struct {
	// ID is "<command>" or "<command>.<subcommand>"; unique.
	ID string `yaml:"id" json:"id"`
	// Command is the top-level CLI command the entry belongs to (a key of the
	// command registry).
	Command string `yaml:"command" json:"command"`
	// Also lists other registry keys this entry covers (flag spellings of the
	// same command, such as --version).
	Also []string `yaml:"also,omitempty" json:"also,omitempty"`
	// Line is the exact command line that answers. It may hold one slot,
	// {product}, {machine} or {thing}, filled from a name in the question.
	Line string `yaml:"line" json:"line"`
	// Run is the author's claim that Line has no side effect and finishes
	// within 10 seconds on a large home. ask runs it only when the command
	// registry ALSO admits the exact line as read-only; otherwise it prints
	// the line for the caller to run.
	Run bool `yaml:"run" json:"run"`
	// Summary says in one plain line what the command tells you.
	Summary string `yaml:"summary" json:"summary"`
	// Questions are 2 to 5 example questions. <product>, <machine> and
	// <thing> stand for a name the question carries.
	Questions []string `yaml:"questions" json:"questions"`
	// Aliases are extra words or phrases that point at this entry.
	Aliases []string `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	// Fresh names where the answer's freshness comes from; empty = live.
	Fresh Fresh `yaml:"fresh,omitempty" json:"fresh,omitempty"`
	// Note is shown when the line is printed rather than run.
	Note string `yaml:"note,omitempty" json:"note,omitempty"`

	Unfilled string `yaml:"unfilled,omitempty" json:"unfilled,omitempty"`
}

// Fresh names the data file an answer comes from. File is relative to the
// Compound home. With Key, the timestamp is read from that dotted JSON key;
// without it, the file's modification time is used.
type Fresh struct {
	File string `yaml:"file,omitempty" json:"file,omitempty"`
	Key  string `yaml:"key,omitempty" json:"key,omitempty"`
	What string `yaml:"what,omitempty" json:"what,omitempty"`
}

// Slots a line may carry, and the name kinds that fill them.
var slotKinds = map[string][]string{
	"{product}": {KindProduct},
	"{machine}": {KindMachine},
	"{thing}":   {KindProduct, KindMachine},
}

// LoadCatalog parses and validates the embedded catalog.
func LoadCatalog() (Catalog, error) {
	return ParseCatalog(embeddedCatalog)
}

// ParseCatalog parses and validates catalog bytes.
func ParseCatalog(data []byte) (Catalog, error) {
	var c Catalog
	if err := yaml.Unmarshal(data, &c); err != nil {
		return Catalog{}, fmt.Errorf("ask catalog: %w", err)
	}
	if err := c.Validate(); err != nil {
		return Catalog{}, err
	}
	return c, nil
}

// Validate checks the shape every entry must have.
func (c Catalog) Validate() error {
	if c.SchemaVersion != CatalogSchemaVersion {
		return fmt.Errorf("ask catalog: schema_version %q, want %q", c.SchemaVersion, CatalogSchemaVersion)
	}
	if len(c.Entries) == 0 {
		return fmt.Errorf("ask catalog: no entries")
	}
	seen := map[string]bool{}
	for _, e := range c.Entries {
		if e.ID == "" || e.Command == "" {
			return fmt.Errorf("ask catalog: entry %q has no id or command", e.ID)
		}
		if seen[e.ID] {
			return fmt.Errorf("ask catalog: duplicate entry %q", e.ID)
		}
		seen[e.ID] = true
		if e.ID != e.Command && !strings.HasPrefix(e.ID, e.Command+".") {
			return fmt.Errorf("ask catalog: entry %q must be named after its command %q", e.ID, e.Command)
		}
		argv := strings.Fields(e.Line)
		if len(argv) < 2 || argv[0] != "compound" || argv[1] != e.Command {
			return fmt.Errorf("ask catalog: entry %q line %q must start with `compound %s`", e.ID, e.Line, e.Command)
		}
		slots := 0
		for _, arg := range argv {
			if strings.HasPrefix(arg, "{") {
				if _, ok := slotKinds[arg]; !ok {
					return fmt.Errorf("ask catalog: entry %q has unknown slot %q", e.ID, arg)
				}
				slots++
			}
		}
		if slots > 1 {
			return fmt.Errorf("ask catalog: entry %q has %d slots, want at most one", e.ID, slots)
		}
		if u := strings.Fields(e.Unfilled); e.Unfilled != "" && (slots == 0 || len(u) < 2 || u[0] != "compound" || u[1] != e.Command || strings.Contains(e.Unfilled, "{")) {
			return fmt.Errorf("ask catalog: entry %q unfilled line must be a slot-free `compound %s` line for a line with a slot", e.ID, e.Command)
		}
		if n := len(e.Questions); n < 2 || n > 5 {
			return fmt.Errorf("ask catalog: entry %q has %d example questions, want 2 to 5", e.ID, n)
		}
		if strings.TrimSpace(e.Summary) == "" {
			return fmt.Errorf("ask catalog: entry %q has no summary", e.ID)
		}
	}
	return nil
}

// Commands returns every registry key the catalog covers, sorted.
func (c Catalog) Commands() []string {
	set := map[string]bool{}
	for _, e := range c.Entries {
		set[e.Command] = true
		for _, a := range e.Also {
			set[a] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Entry returns the entry with this id.
func (c Catalog) Entry(id string) (Entry, bool) {
	for _, e := range c.Entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// DisplayLine is the line with its slot shown as a placeholder
// ({product} -> <product>), the way a person would read it.
func (e Entry) DisplayLine() string {
	line := e.Line
	if slot := e.slot(); slot != "" {
		line = strings.ReplaceAll(line, slot, "<"+strings.Trim(slot, "{}")+">")
	}
	return line
}

// slot returns the slot the line carries, or "".
func (e Entry) slot() string {
	for _, arg := range strings.Fields(e.Line) {
		if _, ok := slotKinds[arg]; ok {
			return arg
		}
	}
	return ""
}
