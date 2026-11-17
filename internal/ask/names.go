package ask

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Name kinds a question can carry.
const (
	KindProduct = "product"
	KindMachine = "machine"
	KindDoor    = "door"
)

// Name is one private name: an app, a machine or a door, with every spelling
// it goes by. ID is what a command line takes (a product group id, an
// inventory resource id, a door name).
type Name struct {
	ID        string   `json:"id" yaml:"id"`
	Kind      string   `json:"kind" yaml:"kind"`
	Spellings []string `json:"spellings,omitempty" yaml:"spellings,omitempty"`
	Source    string   `json:"source,omitempty" yaml:"-"`
}

// FoundName is a name the question carries, and how it was spelled there.
type FoundName struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Spelled string `json:"spelled"`
	Source  string `json:"source,omitempty"`
}

// squash folds a spelling to lower-case letters and digits only, so
// "lantern-ledger", "lantern_ledger", "LanternLedger" and "Lantern Ledger"
// are one key.
func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if isLetterOrDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// minNameLen keeps two-letter spellings ("db", "hh") from matching inside
// ordinary questions.
const minNameLen = 3

// NameIndex finds names in a question, whatever their spelling.
type NameIndex struct {
	bySquash map[string][]Name
	maxWords int
}

// NewNameIndex indexes every spelling of every name, plus the id itself and
// the id after its last ':' (product:a-b -> a-b).
func NewNameIndex(names []Name) *NameIndex {
	idx := &NameIndex{bySquash: map[string][]Name{}, maxWords: 1}
	for _, n := range names {
		if n.ID == "" || n.Kind == "" {
			continue
		}
		spellings := append([]string{n.ID}, n.Spellings...)
		if i := strings.LastIndex(n.ID, ":"); i >= 0 {
			spellings = append(spellings, n.ID[i+1:])
		}
		seen := map[string]bool{}
		for _, s := range spellings {
			key := squash(s)
			if len(key) < minNameLen || seen[key] || stopwords[key] {
				continue
			}
			seen[key] = true
			idx.bySquash[key] = appendName(idx.bySquash[key], n)
			if w := len(strings.Fields(normalize(s))); w > idx.maxWords {
				idx.maxWords = w
			}
		}
	}
	if idx.maxWords > 5 {
		idx.maxWords = 5
	}
	return idx
}

func appendName(list []Name, n Name) []Name {
	for _, have := range list {
		if have.ID == n.ID && have.Kind == n.Kind {
			return list
		}
	}
	return append(list, n)
}

// Len reports how many spellings are indexed.
func (idx *NameIndex) Len() int {
	if idx == nil {
		return 0
	}
	return len(idx.bySquash)
}

// find walks the question's words longest-window first. It returns the
// names found, the kind of the name that starts at each word (product before
// machine before door when one spelling is several), and the kind of the name
// that covers each word ("" when none does).
func (idx *NameIndex) find(words []string) ([]FoundName, []string, []string) {
	covered := make([]string, len(words))
	kindAt := make([]string, len(words))
	if idx == nil || len(idx.bySquash) == 0 {
		return nil, kindAt, covered
	}
	var found []FoundName
	for width := idx.maxWords + 1; width >= 1; width-- {
		for i := 0; i+width <= len(words); i++ {
			if anyCovered(covered[i : i+width]) {
				continue
			}
			key := squash(strings.Join(words[i:i+width], ""))
			names, ok := idx.bySquash[key]
			if !ok {
				continue
			}
			for _, kind := range []string{KindProduct, KindMachine, KindDoor} {
				for _, n := range names {
					if n.Kind != kind {
						continue
					}
					if kindAt[i] == "" {
						kindAt[i] = kind
						for j := i; j < i+width; j++ {
							covered[j] = kind
						}
					}
					found = append(found, FoundName{ID: n.ID, Kind: n.Kind, Spelled: strings.Join(words[i:i+width], " "), Source: n.Source})
				}
			}
		}
	}
	return found, kindAt, covered
}

func anyCovered(span []string) bool {
	for _, c := range span {
		if c != "" {
			return true
		}
	}
	return false
}

// PrivateNamesFile is the optional private names file under the home.
const PrivateNamesFile = "config/ask-names.yaml"

// PrivateNamesSchemaVersion names its shape.
const PrivateNamesSchemaVersion = "compound.ask_names.v0.1"

// PrivateNames is the private names file: extra spellings for names the
// registries hold, names they do not hold, and extra phrases for entries.
type PrivateNames struct {
	SchemaVersion string         `yaml:"schema_version"`
	Names         []Name         `yaml:"names"`
	Aliases       []PrivateAlias `yaml:"aliases"`
}

// PrivateAlias adds question phrases to one catalog entry.
type PrivateAlias struct {
	Entry   string   `yaml:"entry"`
	Phrases []string `yaml:"phrases"`
}

// LoadPrivateNames reads <home>/config/ask-names.yaml. A missing file is not
// an error.
func LoadPrivateNames(homePath string) (PrivateNames, error) {
	path := filepath.Join(homePath, filepath.FromSlash(PrivateNamesFile))
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return PrivateNames{}, nil
	}
	if err != nil {
		return PrivateNames{}, err
	}
	var p PrivateNames
	if err := yaml.Unmarshal(data, &p); err != nil {
		return PrivateNames{}, fmt.Errorf("%s: %w", PrivateNamesFile, err)
	}
	if p.SchemaVersion != PrivateNamesSchemaVersion {
		return PrivateNames{}, fmt.Errorf("%s: schema_version %q, want %q", PrivateNamesFile, p.SchemaVersion, PrivateNamesSchemaVersion)
	}
	for i, n := range p.Names {
		switch n.Kind {
		case KindProduct, KindMachine, KindDoor:
		default:
			return PrivateNames{}, fmt.Errorf("%s: name %q has kind %q, want product, machine or door", PrivateNamesFile, n.ID, n.Kind)
		}
		p.Names[i].Source = PrivateNamesFile
	}
	return p, nil
}

// InventorySnapshotFile and DoorMapFile are the home files names and
// freshness are read from.
const (
	InventorySnapshotFile = "observed/inventory/snapshot.json"
	DoorMapFile           = "observed/door-map/snapshot.json"
)

// machineKinds are inventory resource kinds that are machines.
var machineKinds = map[string]bool{"host": true, "guest": true}

// LoadInventoryMachines reads machine names from the inventory snapshot. A
// label "a / b (detail)" gives the spellings a and b.
func LoadInventoryMachines(homePath string) ([]Name, error) {
	data, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(InventorySnapshotFile)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var snap struct {
		Observation struct {
			Resources []struct {
				ID    string `json:"id"`
				Kind  string `json:"kind"`
				Label string `json:"label"`
			} `json:"resources"`
		} `json:"observation"`
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("%s: %w", InventorySnapshotFile, err)
	}
	var out []Name
	for _, r := range snap.Observation.Resources {
		if !machineKinds[r.Kind] || r.ID == "" {
			continue
		}
		label := r.Label
		if i := strings.Index(label, "("); i >= 0 {
			label = label[:i]
		}
		var spellings []string
		for _, part := range strings.Split(label, "/") {
			if part = strings.TrimSpace(part); part != "" {
				spellings = append(spellings, part)
			}
		}
		out = append(out, Name{ID: r.ID, Kind: KindMachine, Spellings: spellings, Source: InventorySnapshotFile})
	}
	return out, nil
}

// LoadDoorNames reads door names from the door map.
func LoadDoorNames(homePath string) ([]Name, error) {
	data, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(DoorMapFile)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m struct {
		Doors []struct {
			Door string `json:"door"`
		} `json:"doors"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", DoorMapFile, err)
	}
	var out []Name
	for _, d := range m.Doors {
		if d.Door != "" {
			out = append(out, Name{ID: d.Door, Kind: KindDoor, Source: DoorMapFile})
		}
	}
	return out, nil
}

// sortNames orders names deterministically.
func sortNames(names []Name) {
	sort.SliceStable(names, func(i, j int) bool {
		if names[i].Kind != names[j].Kind {
			return names[i].Kind < names[j].Kind
		}
		return names[i].ID < names[j].ID
	})
}
