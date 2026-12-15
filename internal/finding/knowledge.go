package finding

import (
	"context"
	_ "embed"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"
)

const (
	KindObjective   = "objective"
	KindInstruction = "instruction"
	KindDecision    = "decision"
	KindIdea        = "idea"
	KindSuggestion  = "suggestion"
	KindAssumption  = "assumption"
	KindObservation = "observation"
	KindResult      = "result"
	KindMethod      = "method"
	KindCommitment  = "commitment"

	ByOperator = "operator"

	CertaintyMeasured = "measured"
	CertaintyObserved = "observed"
	CertaintyInferred = "inferred"
	CertaintyAssumed  = "assumed"
	CertaintyUnknown  = "unknown"

	OutcomeWorked       = "worked"
	OutcomeFailed       = "failed"
	OutcomeInconclusive = "inconclusive"

	FacetCatalogRelPath = "config/knowledge-facets.yaml"

	maxFacetValueBytes     = 64
	maxRefBytes            = 128
	maxFacetWeight         = 10
	maxFacetValuesPerDim   = 8
	maxWrongIfBytes        = 512
	methodCertaintyRefusal = "a method needs --certainty measured or observed; record a claim nobody has tested yet with --kind assumption"
	kindList               = "objective, instruction, decision, idea, suggestion, assumption, observation, result, method"
	facetCatalogMaxBytes   = 64 << 10
	knowledgeDayLayout     = "2006-01-02"
	knowledgeAgentFallback = "agent"
)

type Knowledge struct {
	Kind          string              `json:"kind"`
	By            string              `json:"by,omitempty"`
	Certainty     string              `json:"certainty,omitempty"`
	Facets        map[string][]string `json:"facets,omitempty"`
	Scope         string              `json:"scope,omitempty"`
	OccurredFrom  string              `json:"occurred_from,omitempty"`
	OccurredUntil string              `json:"occurred_until,omitempty"`
	ReviewBy      string              `json:"review_by,omitempty"`
	WrongIf       string              `json:"wrong_if,omitempty"`
	Outcome       string              `json:"outcome,omitempty"`
	Quote         string              `json:"quote,omitempty"`
	Source        string              `json:"source,omitempty"`
	Contradicts   []string            `json:"contradicts,omitempty"`
	Supports      []string            `json:"supports,omitempty"`
	Correction    string              `json:"correction,omitempty"`
}

type KnowledgeRefusal struct {
	Reason string
}

func (e *KnowledgeRefusal) Error() string {
	return "knowledge note refused: " + e.Reason
}

func refuse(format string, args ...any) error {
	return &KnowledgeRefusal{Reason: fmt.Sprintf(format, args...)}
}

var (
	recordKinds    = map[string]bool{KindObjective: true, KindInstruction: true, KindDecision: true, KindIdea: true, KindSuggestion: true, KindAssumption: true, KindObservation: true, KindResult: true, KindMethod: true}
	operatorOnly   = map[string]bool{KindObjective: true, KindInstruction: true, KindIdea: true}
	certainties    = map[string]bool{CertaintyMeasured: true, CertaintyObserved: true, CertaintyInferred: true, CertaintyAssumed: true, CertaintyUnknown: true}
	outcomes       = map[string]bool{OutcomeWorked: true, OutcomeFailed: true, OutcomeInconclusive: true}
	scopeDims      = map[string]bool{"campaign": true, "experiment": true, "product": true}
	facetValueForm = regexp.MustCompile(`^[a-z0-9._/:-]+$`)
	feedRefForm    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*:\S+$`)
	findingIDForm  = regexp.MustCompile(`^find_[0-9a-f]{12}$`)
)

func IsOperatorKind(k Knowledge) bool {
	return operatorOnly[k.Kind] || (k.Kind == KindDecision && k.By == ByOperator)
}

func KnownKind(kind string) bool {
	return recordKinds[kind] || kind == KindCommitment
}

func NormalizeFacetValue(raw string) (string, error) {
	value := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(raw))), "-")
	if value == "" {
		return "", fmt.Errorf("facet value is empty")
	}
	if len(value) > maxFacetValueBytes {
		return "", fmt.Errorf("facet value %q is longer than %d bytes", value, maxFacetValueBytes)
	}
	if !facetValueForm.MatchString(value) {
		return "", fmt.Errorf("facet value %q may hold only a-z 0-9 . _ / : -", value)
	}
	return value, nil
}

func ParseFacet(raw string) (string, string, error) {
	dim, value, ok := strings.Cut(raw, "=")
	dim = strings.ToLower(strings.TrimSpace(dim))
	if !ok || dim == "" {
		return "", "", fmt.Errorf("facet %q must read dimension=value", raw)
	}
	norm, err := NormalizeFacetValue(value)
	if err != nil {
		return "", "", err
	}
	return dim, norm, nil
}

func parseDay(field, value string) error {
	if value == "" {
		return nil
	}
	if _, err := time.Parse(knowledgeDayLayout, value); err != nil {
		return refuse("%s %q is not a date (YYYY-MM-DD)", field, value)
	}
	return nil
}

func Visible(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) && !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) && unicode.IsGraphic(r) {
			return true
		}
	}
	return false
}

func DisplayText(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)), " ")
}

type knowledgeCheck struct {
	producedBy string
	evidence   int
	supersedes string
	feed       bool
	refExists  func(id string) error
}

func prepareKnowledge(homePath string, f *Finding, cat FacetCatalog) error {
	k, err := checkKnowledge(*f.Knowledge, cat, knowledgeCheck{
		producedBy: f.ProducedBy, evidence: len(dedupe(f.EvidenceRefs)), supersedes: f.Supersedes,
		refExists: func(id string) error { return findingExists(homePath, id) },
	})
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(f.Supersedes); s != "" {
		if err := findingExists(homePath, s); err != nil {
			return err
		}
	}
	f.Knowledge = &k
	return nil
}

func checkKnowledge(k Knowledge, cat FacetCatalog, in knowledgeCheck) (Knowledge, error) {
	k.Kind = strings.ToLower(strings.TrimSpace(k.Kind))
	if k.Kind == "" {
		return k, refuse("kind is required (one of " + kindList + ")")
	}
	if !recordKinds[k.Kind] && !(in.feed && k.Kind == KindCommitment) {
		return k, refuse("kind %q is unknown (one of "+kindList+")", clipUTF8(k.Kind, 40))
	}
	k.By = strings.TrimSpace(k.By)
	switch {
	case k.By == ByOperator:
	case k.By == "" || k.By == "agent":
		name := strings.TrimPrefix(DisplayText(in.producedBy), "agent:")
		if name == "" {
			name = knowledgeAgentFallback
		}
		k.By = "agent:" + name
	case strings.HasPrefix(k.By, "agent:") && DisplayText(strings.TrimPrefix(k.By, "agent:")) != "":
	default:
		return k, refuse("by must be operator or agent:<name>")
	}
	k.Quote, k.Source, k.Correction = strings.TrimSpace(k.Quote), strings.TrimSpace(k.Source), strings.TrimSpace(k.Correction)
	k.WrongIf = strings.TrimSpace(k.WrongIf)
	operator := k.By == ByOperator
	if k.Kind != KindCommitment {
		if operator && (!Visible(k.Quote) || !Visible(k.Source)) {
			return k, refuse("a note by operator needs --quote (the user's exact words) and --source (where they said it), both visible")
		}
		if operatorOnly[k.Kind] && !operator {
			return k, refuse("kind %s is only for the user's own words: use --by operator with --quote and --source, or record a suggestion", k.Kind)
		}
		if k.Kind == KindSuggestion && operator {
			return k, refuse("a suggestion is an agent's; the user's words are an idea, an instruction, an objective or a decision")
		}
	}
	k.Certainty = strings.ToLower(strings.TrimSpace(k.Certainty))
	if k.Certainty == "" {
		k.Certainty = CertaintyUnknown
	}
	if k.Kind == KindMethod && k.Certainty != CertaintyMeasured && k.Certainty != CertaintyObserved && Visible(k.Source) {
		return k, refuse(methodCertaintyRefusal)
	}
	if !certainties[k.Certainty] {
		return k, refuse("certainty must be one of measured, observed, inferred, assumed, unknown")
	}
	if k.Kind == KindAssumption {
		k.Certainty = CertaintyAssumed
	}
	facets, err := normalizeFacets(k.Facets, cat)
	if err != nil {
		return k, err
	}
	k.Facets = facets
	if err := applyScope(&k); err != nil {
		return k, err
	}
	for dim, values := range k.Facets {
		if len(values) > maxFacetValuesPerDim {
			return k, refuse("facet %s has %d values; at most %d", dim, len(values), maxFacetValuesPerDim)
		}
	}
	if k.Kind == KindDecision && !operator && k.Scope == "" {
		return k, refuse("an agent decision needs a scope so it stays inside it: add --scope campaign:<name> (or experiment:<name>, product:<name>)")
	}
	for _, d := range []struct{ field, value string }{{"occurred_from", k.OccurredFrom}, {"occurred_until", k.OccurredUntil}, {"review_by", k.ReviewBy}} {
		if err := parseDay(d.field, d.value); err != nil {
			return k, err
		}
	}
	if k.OccurredUntil != "" && k.OccurredFrom == "" {
		k.OccurredFrom = k.OccurredUntil
	}
	if k.OccurredUntil != "" && k.OccurredUntil < k.OccurredFrom {
		return k, refuse("occurred_until %s is before occurred_from %s", k.OccurredUntil, k.OccurredFrom)
	}
	k.Outcome = strings.ToLower(strings.TrimSpace(k.Outcome))
	if k.Kind == KindResult {
		if !outcomes[k.Outcome] {
			return k, refuse("a result needs --outcome worked, failed or inconclusive")
		}
		if len(k.Facets["channel"]) == 0 && len(k.Facets["experiment"]) == 0 {
			return k, refuse("a result needs at least one --facet channel=<value> or --facet experiment=<value>")
		}
	} else if k.Outcome != "" {
		return k, refuse("--outcome is only for a result")
	}
	if err := checkWrongIf(k); err != nil {
		return k, err
	}
	if k.Kind == KindMethod {
		if err := checkMethod(k); err != nil {
			return k, err
		}
	}
	if k.Kind == KindObservation && (k.Certainty == CertaintyMeasured || k.Certainty == CertaintyObserved) && DisplayText(k.Source) == "" && in.evidence == 0 {
		return k, refuse("an observation with certainty %s needs --source or at least one --evidence ref", k.Certainty)
	}
	if !in.feed && k.Correction != "" && strings.TrimSpace(in.supersedes) == "" {
		return k, refuse("--correction needs --supersedes <the id it replaces>")
	}
	k.Contradicts, k.Supports = dedupe(k.Contradicts), dedupe(k.Supports)
	if in.refExists != nil {
		for _, id := range k.Supports {
			if contains(k.Contradicts, id) {
				return k, refuse("%s is listed in both --supports and --contradicts; a note either supports it or contradicts it", clipUTF8(id, maxRefBytes))
			}
		}
	}
	for _, id := range append(append([]string(nil), k.Contradicts...), k.Supports...) {
		switch {
		case len(id) > maxRefBytes:
			return k, refuse("a linked id is longer than %d bytes", maxRefBytes)
		case strings.HasPrefix(id, "find_") && in.refExists != nil:
			if err := in.refExists(id); err != nil {
				return k, err
			}
		case strings.HasPrefix(id, "find_"):
			if !findingIDForm.MatchString(id) {
				return k, refuse("%s is not a finding id", id)
			}
		case !feedRefForm.MatchString(id):
			return k, refuse("a linked id is neither a finding id (find_...) nor a feed line id (prefix:id)")
		}
	}
	return k, nil
}

func checkWrongIf(k Knowledge) error {
	if k.WrongIf == "" {
		return nil
	}
	if k.Kind != KindMethod && k.Kind != KindAssumption {
		return refuse("--wrong-if is only for a method or an assumption")
	}
	if len(k.WrongIf) > maxWrongIfBytes {
		return refuse("--wrong-if is longer than %d bytes; say the result that would show it wrong in one short sentence", maxWrongIfBytes)
	}
	return nil
}

func checkMethod(k Knowledge) error {
	switch {
	case !Visible(k.Source):
		return refuse("a method needs --source: add where the rule comes from (a study, a dataset or your own tests)")
	case k.Certainty != CertaintyMeasured && k.Certainty != CertaintyObserved:
		return refuse(methodCertaintyRefusal)
	case k.ReviewBy == "":
		return refuse("a method needs --review-by: add the day it must be checked again (YYYY-MM-DD)")
	case !Visible(k.WrongIf):
		return refuse("a method needs --wrong-if: add the result that would show the rule wrong")
	case len(k.Facets["area"]) == 0:
		return refuse("a method needs at least one --facet area=<value>: add the area of work it is for")
	}
	return nil
}

func findingExists(homePath, id string) error {
	if err := validID(id); err != nil {
		return refuse("%v", err)
	}
	if _, err := os.Stat(filepath.Join(homePath, Subdir, id+".json")); err != nil {
		return refuse("%s names no existing finding", id)
	}
	return nil
}

func normalizeFacets(in map[string][]string, cat FacetCatalog) (map[string][]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := map[string][]string{}
	for rawDim, values := range in {
		dim := strings.ToLower(strings.TrimSpace(rawDim))
		if !cat.Known(dim) {
			return nil, refuse("facet dimension %q is unknown (known: %s)", dim, strings.Join(cat.Dimensions(), " "))
		}
		for _, raw := range values {
			value, err := NormalizeFacetValue(raw)
			if err != nil {
				return nil, refuse("%v", err)
			}
			out[dim] = appendUnique(out[dim], value)
			if len(out[dim]) > maxFacetValuesPerDim {
				return nil, refuse("facet %s has %d values; at most %d", dim, len(out[dim]), maxFacetValuesPerDim)
			}
		}
	}
	for dim := range out {
		sort.Strings(out[dim])
	}
	return out, nil
}

func applyScope(k *Knowledge) error {
	raw := strings.TrimSpace(k.Scope)
	if raw == "" {
		k.Scope = ""
		return nil
	}
	dim, value, ok := strings.Cut(raw, ":")
	dim = strings.ToLower(strings.TrimSpace(dim))
	if !ok || !scopeDims[dim] {
		return refuse("scope must read campaign:<name>, experiment:<name> or product:<name>")
	}
	norm, err := NormalizeFacetValue(value)
	if err != nil {
		return refuse("scope must read campaign:<name>, experiment:<name> or product:<name> with a-z 0-9 . _ / : - only")
	}
	k.Scope = dim + ":" + norm
	if k.Facets == nil {
		k.Facets = map[string][]string{}
	}
	if !contains(k.Facets[dim], norm) {
		k.Facets[dim] = append(k.Facets[dim], norm)
		sort.Strings(k.Facets[dim])
	}
	return nil
}

func ScopeParts(scope string) (string, string) {
	dim, value, _ := strings.Cut(scope, ":")
	return dim, value
}

func appendUnique(list []string, value string) []string {
	if contains(list, value) {
		return list
	}
	return append(list, value)
}

func contains(list []string, value string) bool {
	for _, v := range list {
		if v == value {
			return true
		}
	}
	return false
}

var KnowledgeValueFlags = []string{
	"--kind", "--by", "--quote", "--source", "--certainty", "--facet", "--scope",
	"--when", "--review-by", "--wrong-if", "--outcome", "--correction", "--contradicts", "--supports",
}

func KnowledgeFromFlags(values func(name string) []string) (*Knowledge, error) {
	used := false
	for _, name := range KnowledgeValueFlags {
		if len(values(name)) > 0 {
			used = true
			break
		}
	}
	if !used {
		return nil, nil
	}
	last := func(name string) string {
		v := values(name)
		if len(v) == 0 {
			return ""
		}
		return v[len(v)-1]
	}
	k := &Knowledge{
		Kind: last("--kind"), By: last("--by"), Quote: last("--quote"), Source: last("--source"),
		Certainty: last("--certainty"), Scope: last("--scope"), ReviewBy: last("--review-by"), WrongIf: last("--wrong-if"),
		Outcome: last("--outcome"), Correction: last("--correction"),
		Contradicts: splitRefs(values("--contradicts")), Supports: splitRefs(values("--supports")),
	}
	if strings.TrimSpace(k.Kind) == "" {
		return nil, refuse("--kind is required with any knowledge flag")
	}
	if len(values("--wrong-if")) > 0 && strings.TrimSpace(k.WrongIf) == "" {
		return nil, refuse("--wrong-if is empty; say the result that would show the note wrong")
	}
	if when := strings.TrimSpace(last("--when")); when != "" {
		from, until, _ := strings.Cut(when, "..")
		k.OccurredFrom, k.OccurredUntil = strings.TrimSpace(from), strings.TrimSpace(until)
	}
	for _, raw := range values("--facet") {
		dim, _, ok := strings.Cut(raw, "=")
		if !ok {
			return nil, refuse("facet %q must read dimension=value", raw)
		}
		if k.Facets == nil {
			k.Facets = map[string][]string{}
		}
		key := strings.ToLower(strings.TrimSpace(dim))
		k.Facets[key] = append(k.Facets[key], strings.TrimSpace(raw[len(dim)+1:]))
	}
	return k, nil
}

func splitRefs(values []string) []string {
	var out []string
	for _, v := range values {
		for _, ref := range strings.Split(v, ",") {
			if ref = strings.TrimSpace(ref); ref != "" {
				out = append(out, ref)
			}
		}
	}
	return out
}

type FacetAlias struct {
	Dim    string
	Value  string
	Phrase string
}

type FacetCatalog struct {
	weights   map[string]float64
	aliases   []FacetAlias
	listed    map[string]bool
	staleDays map[string]int
	problems  []string
}

type facetCatalogFile struct {
	Dimensions map[string]struct {
		Weight *float64 `yaml:"weight"`
		Values map[string]struct {
			Aliases []string `yaml:"aliases"`
		} `yaml:"values"`
	} `yaml:"dimensions"`
	StaleAfterDays map[string]int `yaml:"stale_after_days"`
}

//go:embed knowledge_facets.yaml
var embeddedFacetCatalog []byte

var (
	embeddedCatalogOnce sync.Once
	embeddedCatalog     facetCatalogFile
	embeddedCatalogErr  error
)

func LoadFacetCatalog(homePath string) (FacetCatalog, error) {
	return LoadFacetCatalogContext(context.Background(), homePath)
}

func LoadFacetCatalogContext(ctx context.Context, homePath string) (FacetCatalog, error) {
	if err := ctx.Err(); err != nil {
		return FacetCatalog{}, err
	}
	embeddedCatalogOnce.Do(func() {
		embeddedCatalogErr = yaml.Unmarshal(embeddedFacetCatalog, &embeddedCatalog)
	})
	if embeddedCatalogErr != nil {
		return FacetCatalog{}, fmt.Errorf("embedded knowledge facets: %w", embeddedCatalogErr)
	}
	cat := FacetCatalog{weights: map[string]float64{}, listed: map[string]bool{}, staleDays: map[string]int{}}
	cat.merge(embeddedCatalog)
	if strings.TrimSpace(homePath) == "" {
		return cat, nil
	}
	data, present, err := readRegularCappedContext(ctx, filepath.Join(homePath, filepath.FromSlash(FacetCatalogRelPath)), FacetCatalogRelPath, facetCatalogMaxBytes, false)
	if !present {
		return cat, nil
	}
	if err != nil {
		return cat, err
	}
	var overlay facetCatalogFile
	if err := yaml.Unmarshal(data, &overlay); err != nil {
		return cat, fmt.Errorf("%s is not valid YAML: %w", FacetCatalogRelPath, err)
	}
	cat.merge(overlay)
	return cat, nil
}

func (c *FacetCatalog) merge(file facetCatalogFile) {
	for rawDim, dim := range file.Dimensions {
		name := strings.ToLower(strings.TrimSpace(rawDim))
		if name == "" {
			continue
		}
		_, known := c.weights[name]
		switch {
		case dim.Weight != nil && !math.IsNaN(*dim.Weight) && !math.IsInf(*dim.Weight, 0) && *dim.Weight >= 0 && *dim.Weight <= maxFacetWeight:
			c.weights[name] = *dim.Weight
		case dim.Weight != nil:
			c.problems = append(c.problems, fmt.Sprintf("%s: weight of %s must be a number from 0 to %d; the default is used", FacetCatalogRelPath, clipUTF8(name, 40), maxFacetWeight))
			if !known {
				c.weights[name] = 1
			}
		case !known:
			c.weights[name] = 1
		}
		for rawValue, value := range dim.Values {
			norm, err := NormalizeFacetValue(rawValue)
			if err != nil {
				continue
			}
			if c.listed == nil {
				c.listed = map[string]bool{}
			}
			c.listed[name+"="+norm] = true
			for _, phrase := range value.Aliases {
				if phrase = strings.ToLower(strings.Join(strings.Fields(phrase), " ")); phrase != "" {
					c.aliases = append(c.aliases, FacetAlias{Dim: name, Value: norm, Phrase: phrase})
				}
			}
		}
	}
	for kind, days := range file.StaleAfterDays {
		c.staleDays[strings.ToLower(strings.TrimSpace(kind))] = days
	}
	sort.Slice(c.aliases, func(i, j int) bool {
		a, b := c.aliases[i], c.aliases[j]
		if a.Dim != b.Dim {
			return a.Dim < b.Dim
		}
		if a.Value != b.Value {
			return a.Value < b.Value
		}
		return a.Phrase < b.Phrase
	})
}

func (c FacetCatalog) Problems() []string {
	return append([]string(nil), c.problems...)
}

func (c FacetCatalog) Known(dim string) bool {
	_, ok := c.weights[dim]
	return ok
}

func (c FacetCatalog) Weight(dim string) float64 {
	return c.weights[dim]
}

func (c FacetCatalog) Dimensions() []string {
	out := make([]string, 0, len(c.weights))
	for dim := range c.weights {
		out = append(out, dim)
	}
	sort.Strings(out)
	return out
}

func (c FacetCatalog) Listed(dim, value string) bool {
	return c.listed[dim+"="+value]
}

func (c FacetCatalog) Aliases() []FacetAlias {
	return append([]FacetAlias(nil), c.aliases...)
}

func (c FacetCatalog) StaleAfterDays(kind string) int {
	return c.staleDays[kind]
}

func KnowledgeJSONSchema() map[string]any {
	str := func(max int) map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "maxLength": max}
	}
	ids := map[string]any{"type": "array", "maxItems": 16, "items": map[string]any{"type": "string", "maxLength": 256, "pattern": `^(find_[0-9a-f]{12}|[A-Za-z][A-Za-z0-9_-]*:\S+)$`}}
	day := map[string]any{"type": "string", "pattern": `^[0-9]{4}-[0-9]{2}-[0-9]{2}$`}
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"kind"},
		"properties": map[string]any{
			"kind":           map[string]any{"type": "string", "enum": []string{KindObjective, KindInstruction, KindDecision, KindIdea, KindSuggestion, KindAssumption, KindObservation, KindResult, KindMethod}},
			"by":             str(128),
			"certainty":      map[string]any{"type": "string", "enum": []string{CertaintyMeasured, CertaintyObserved, CertaintyInferred, CertaintyAssumed, CertaintyUnknown}},
			"facets":         map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "maxItems": maxFacetValuesPerDim, "items": str(maxFacetValueBytes)}},
			"scope":          str(80),
			"occurred_from":  day,
			"occurred_until": day,
			"review_by":      day,
			"wrong_if":       str(maxWrongIfBytes),
			"outcome":        map[string]any{"type": "string", "enum": []string{OutcomeWorked, OutcomeFailed, OutcomeInconclusive}},
			"quote":          str(4096),
			"source":         str(1024),
			"contradicts":    ids,
			"supports":       ids,
			"correction":     str(2048),
		},
	}
}
