package projection

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const InventoryKindsSchemaVersion = "compound.system_inventory_kinds.v0.2"

const inventoryKindsSchemaV01 = "compound.system_inventory_kinds.v0.1"

const (
	InventoryMeaningDepends  = "depends"
	InventoryMeaningContains = "contains"
	InventoryMeaningRoute    = "route"
	InventoryMeaningIdentity = "identity"
	InventoryMeaningBackup   = "backup"
	InventoryMeaningOther    = "other"
)

const InventoryRelParent = "parent"

const inventoryWarnIsFalse = "is_false"

const InventoryKindsOverlayRel = "config/inventory-kinds.yaml"

const maxInventoryKindsBytes = 1 << 20

const (
	InventoryGroupIdentity = "identity"
	InventoryGroupUse      = "use"
	InventoryGroupCost     = "cost"
	InventoryGroupCredit   = "credit"
	InventoryGroupLimit    = "limit"
	InventoryGroupOther    = "other"
)

//go:embed inventory_kinds.yaml
var embeddedInventoryKinds []byte

var inventoryTokenRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type InventoryKindsFile struct {
	SchemaVersion string              `yaml:"schema_version" json:"schema_version"`
	Relations     []InventoryRelation `yaml:"relations" json:"relations"`
	Kinds         []InventoryKind     `yaml:"kinds" json:"kinds"`
}

type InventoryRelation struct {
	ID           string `yaml:"id" json:"id"`
	Title        string `yaml:"title" json:"title"`
	InverseTitle string `yaml:"inverse_title" json:"inverse_title"`
	Meaning      string `yaml:"meaning" json:"meaning"`
}

type InventoryKind struct {
	ID       string              `yaml:"id" json:"id"`
	Title    string              `yaml:"title" json:"title"`
	Question string              `yaml:"question" json:"question"`
	Facts    []InventoryFactSpec `yaml:"facts" json:"facts"`
}

type InventoryFactSpec struct {
	Name     string   `yaml:"name" json:"name"`
	Title    string   `yaml:"title" json:"title"`
	Unit     string   `yaml:"unit" json:"unit"`
	Group    string   `yaml:"group" json:"group"`
	WarnAt   *float64 `yaml:"warn_at,omitempty" json:"warn_at,omitempty"`
	WarnWhen string   `yaml:"warn_when,omitempty" json:"warn_when,omitempty"`
}

type InventoryKindSet struct {
	Kinds        []InventoryKind
	Relations    []InventoryRelation
	OverlayPath  string
	OverlayError string
}

func (s InventoryKindSet) Kind(id string) (InventoryKind, bool) {
	for _, k := range s.Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return InventoryKind{}, false
}

func (k InventoryKind) Fact(name string) (InventoryFactSpec, bool) {
	for _, f := range k.Facts {
		if f.Name == name {
			return f, true
		}
	}
	return InventoryFactSpec{}, false
}

func (s InventoryKindSet) KindIDs() []string {
	out := make([]string, 0, len(s.Kinds))
	for _, k := range s.Kinds {
		out = append(out, k.ID)
	}
	return out
}

func (s InventoryKindSet) Relation(id string) (InventoryRelation, bool) {
	if id == InventoryRelParent {
		id = "runs_on"
	}
	for _, r := range s.Relations {
		if r.ID == id {
			return r, true
		}
	}
	return InventoryRelation{}, false
}

func (s InventoryKindSet) NearestRelation(id string) string {
	best, bestD := "", -1
	for _, r := range s.Relations {
		if d := inventoryEditDistance(id, r.ID); bestD < 0 || d < bestD {
			best, bestD = r.ID, d
		}
	}
	return best
}

func inventoryEditDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func LoadInventoryKinds(homePath string) (InventoryKindSet, error) {
	base, err := ParseInventoryKinds(embeddedInventoryKinds)
	if err != nil {
		return InventoryKindSet{}, fmt.Errorf("embedded inventory kinds: %w", err)
	}
	if err := ValidateInventoryKinds(base.Kinds); err != nil {
		return InventoryKindSet{}, fmt.Errorf("embedded inventory kinds: %w", err)
	}
	if err := ValidateInventoryRelations(base.Relations); err != nil {
		return InventoryKindSet{}, fmt.Errorf("embedded inventory kinds: %w", err)
	}
	set := InventoryKindSet{Kinds: base.Kinds, Relations: base.Relations}
	if strings.TrimSpace(homePath) == "" {
		return set, nil
	}
	path := filepath.Join(homePath, filepath.FromSlash(InventoryKindsOverlayRel))
	data, err := readInventoryKindsOverlay(path)
	if errors.Is(err, os.ErrNotExist) {
		return set, nil
	}
	set.OverlayPath = path
	if err != nil {
		set.OverlayError = err.Error()
		return set, nil
	}
	overlay, err := ParseInventoryKinds(data)
	if err != nil {
		set.OverlayError = "overlay " + InventoryKindsOverlayRel + ": " + err.Error()
		return set, nil
	}
	merged := MergeInventoryKinds(base.Kinds, overlay.Kinds)
	if err := ValidateInventoryKinds(merged); err != nil {
		set.OverlayError = "overlay " + InventoryKindsOverlayRel + ": " + err.Error()
		return set, nil
	}
	mergedRels := MergeInventoryRelations(base.Relations, overlay.Relations)
	if err := ValidateInventoryRelations(mergedRels); err != nil {
		set.OverlayError = "overlay " + InventoryKindsOverlayRel + ": " + err.Error()
		return set, nil
	}
	set.Kinds = merged
	set.Relations = mergedRels
	return set, nil
}

func readInventoryKindsOverlay(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxInventoryKindsBytes+1))
	if err != nil {
		return nil, fmt.Errorf("overlay %s: %w", InventoryKindsOverlayRel, err)
	}
	if len(data) > maxInventoryKindsBytes {
		return nil, fmt.Errorf("overlay %s exceeds %d bytes", InventoryKindsOverlayRel, maxInventoryKindsBytes)
	}
	return data, nil
}

func ParseInventoryKinds(data []byte) (InventoryKindsFile, error) {
	var file InventoryKindsFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return InventoryKindsFile{}, fmt.Errorf("empty kinds file")
		}
		return InventoryKindsFile{}, fmt.Errorf("parse kinds: %w", err)
	}
	switch file.SchemaVersion {
	case "", InventoryKindsSchemaVersion:
	case inventoryKindsSchemaV01:
		if len(file.Relations) > 0 {
			return InventoryKindsFile{}, fmt.Errorf("relations need kinds schema %q", InventoryKindsSchemaVersion)
		}
	default:
		return InventoryKindsFile{}, fmt.Errorf("unsupported kinds schema %q (want %q)", file.SchemaVersion, InventoryKindsSchemaVersion)
	}
	return file, nil
}

func ValidateInventoryRelations(rels []InventoryRelation) error {
	seen := map[string]bool{}
	for i, r := range rels {
		if !inventoryTokenRe.MatchString(r.ID) {
			return fmt.Errorf("relation %d: id %q must be lowercase letters, digits and _", i, r.ID)
		}
		if r.ID == InventoryRelParent {
			return fmt.Errorf("relation %q is reserved: parent counts as runs_on", r.ID)
		}
		if seen[r.ID] {
			return fmt.Errorf("relation %q is listed twice", r.ID)
		}
		seen[r.ID] = true
		if strings.TrimSpace(r.Title) == "" || strings.TrimSpace(r.InverseTitle) == "" {
			return fmt.Errorf("relation %q needs title and inverse_title", r.ID)
		}
		switch r.Meaning {
		case InventoryMeaningDepends, InventoryMeaningContains, InventoryMeaningRoute,
			InventoryMeaningIdentity, InventoryMeaningBackup, InventoryMeaningOther:
		default:
			return fmt.Errorf("relation %q: unknown meaning %q (want depends, contains, route, identity, backup or other)", r.ID, r.Meaning)
		}
	}
	if !seen["runs_on"] {
		return fmt.Errorf("relation runs_on is missing (parent counts as runs_on)")
	}
	return nil
}

func MergeInventoryRelations(base, overlay []InventoryRelation) []InventoryRelation {
	out := append([]InventoryRelation(nil), base...)
	index := map[string]int{}
	for i, r := range out {
		index[r.ID] = i
	}
	for _, o := range overlay {
		i, exists := index[o.ID]
		if !exists {
			index[o.ID] = len(out)
			out = append(out, o)
			continue
		}
		r := out[i]
		if strings.TrimSpace(o.Title) != "" {
			r.Title = o.Title
		}
		if strings.TrimSpace(o.InverseTitle) != "" {
			r.InverseTitle = o.InverseTitle
		}
		if o.Meaning != "" {
			r.Meaning = o.Meaning
		}
		out[i] = r
	}
	return out
}

func ValidateInventoryKinds(kinds []InventoryKind) error {
	if len(kinds) == 0 {
		return fmt.Errorf("no kinds")
	}
	seen := map[string]bool{}
	for i, k := range kinds {
		if !inventoryTokenRe.MatchString(k.ID) {
			return fmt.Errorf("kind %d: id %q must be lowercase letters, digits and _", i, k.ID)
		}
		if seen[k.ID] {
			return fmt.Errorf("kind %q is listed twice", k.ID)
		}
		seen[k.ID] = true
		if strings.TrimSpace(k.Title) == "" {
			return fmt.Errorf("kind %q has no title", k.ID)
		}
		names := map[string]bool{}
		for j, f := range k.Facts {
			if !inventoryTokenRe.MatchString(f.Name) {
				return fmt.Errorf("kind %q fact %d: name %q must be lowercase letters, digits and _", k.ID, j, f.Name)
			}
			if names[f.Name] {
				return fmt.Errorf("kind %q lists fact %q twice", k.ID, f.Name)
			}
			names[f.Name] = true
			if strings.TrimSpace(f.Title) == "" {
				return fmt.Errorf("kind %q fact %q has no title", k.ID, f.Name)
			}
			switch f.Group {
			case InventoryGroupIdentity, InventoryGroupUse, InventoryGroupCost, InventoryGroupCredit, InventoryGroupLimit:
			default:
				return fmt.Errorf("kind %q fact %q: unknown group %q (want identity, use, cost, credit or limit)", k.ID, f.Name, f.Group)
			}
			switch {
			case f.WarnAt == nil && f.WarnWhen == "":
			case f.WarnWhen == inventoryWarnIsFalse:
				if f.WarnAt != nil {
					return fmt.Errorf("kind %q fact %q: warn_when is_false takes no warn_at", k.ID, f.Name)
				}
			case f.WarnAt == nil:
				return fmt.Errorf("kind %q fact %q: warn_when needs warn_at", k.ID, f.Name)
			case f.WarnWhen != "above" && f.WarnWhen != "below":
				return fmt.Errorf("kind %q fact %q: warn_when must be above or below, got %q", k.ID, f.Name, f.WarnWhen)
			}
		}
	}
	return nil
}

func MergeInventoryKinds(base, overlay []InventoryKind) []InventoryKind {
	out := make([]InventoryKind, 0, len(base)+len(overlay))
	index := map[string]int{}
	for _, k := range base {
		k.Facts = append([]InventoryFactSpec(nil), k.Facts...)
		index[k.ID] = len(out)
		out = append(out, k)
	}
	for _, ok := range overlay {
		i, exists := index[ok.ID]
		if !exists {
			ok.Facts = append([]InventoryFactSpec(nil), ok.Facts...)
			index[ok.ID] = len(out)
			out = append(out, ok)
			continue
		}
		k := out[i]
		if strings.TrimSpace(ok.Title) != "" {
			k.Title = ok.Title
		}
		if strings.TrimSpace(ok.Question) != "" {
			k.Question = ok.Question
		}
		for _, of := range ok.Facts {
			k.Facts = mergeInventoryFact(k.Facts, of)
		}
		out[i] = k
	}
	return out
}

func mergeInventoryFact(facts []InventoryFactSpec, of InventoryFactSpec) []InventoryFactSpec {
	for i, f := range facts {
		if f.Name != of.Name {
			continue
		}
		if of.Title != "" {
			f.Title = of.Title
		}
		if of.Unit != "" {
			f.Unit = of.Unit
		}
		if of.Group != "" {
			f.Group = of.Group
		}
		if of.WarnAt != nil {
			v := *of.WarnAt
			f.WarnAt = &v
		}
		if of.WarnWhen != "" {
			f.WarnWhen = of.WarnWhen
		}
		facts[i] = f
		return facts
	}
	return append(facts, of)
}
