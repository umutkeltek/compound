package product

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"compound/internal/finding"
)

// GrowthAreaSchemaVersion is the contract version of the one-area brief.
const GrowthAreaSchemaVersion = "compound.product_growth_area.v0.1"

// GrowthUsageError is a caller mistake (a missing flag or an unknown area id),
// not a failure of the projection.
type GrowthUsageError struct{ Msg string }

func (e *GrowthUsageError) Error() string { return e.Msg }

// GrowthAreaRef names a related area and its status for this product.
type GrowthAreaRef struct {
	AreaID string `json:"area_id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// GrowthBriefArea is the catalog row resolved for one product.
type GrowthBriefArea struct {
	ID       string              `json:"id"`
	Number   int                 `json:"number"`
	Group    string              `json:"group"`
	Title    string              `json:"title"`
	Question string              `json:"question"`
	Forms    []string            `json:"forms"`
	Inputs   []string            `json:"inputs"`
	Applies  map[string][]string `json:"applies"`
	Needs    []string            `json:"needs"`
	Branch   string              `json:"branch"`
	Skills   []string            `json:"skills"`
}

// GrowthAreaBrief is what a skill or agent reads before working one area of
// one product.
type GrowthAreaBrief struct {
	KnownBy        string             `json:"known_by,omitempty"`
	SchemaVersion  string             `json:"schema_version"`
	GeneratedAt    string             `json:"generated_at"`
	AsOf           string             `json:"as_of"`
	Boundary       string             `json:"boundary"`
	ProductID      string             `json:"product_id"`
	Name           string             `json:"name"`
	Profile        GrowthProfile      `json:"profile"`
	Area           GrowthBriefArea    `json:"area"`
	Audit          GrowthAudit        `json:"audit"`
	Needs          []GrowthAreaRef    `json:"needs"`
	Unblocks       []GrowthAreaRef    `json:"unblocks"`
	Hypotheses     GrowthAreaBriefHyp `json:"hypotheses"`
	Methods        []GrowthAreaMethod `json:"methods,omitempty"`
	MethodProblems []string           `json:"method_problems,omitempty"`
	Record         string             `json:"record"`
}

type GrowthAreaMethod struct {
	Products     []string `json:"products,omitempty"`
	ID           string   `json:"id"`
	Rule         string   `json:"rule"`
	Grade        string   `json:"grade"`
	Held         int32    `json:"held"`
	Missed       int32    `json:"missed"`
	Status       string   `json:"status"`
	ReviewDue    string   `json:"review_due,omitempty"`
	DisputedBy   []string `json:"disputed_by,omitempty"`
	DisputedMore int32    `json:"disputed_more,omitempty"`
}

// GrowthAreaBriefHyp counts the product's open hypotheses.
type GrowthAreaBriefHyp struct {
	Open int `json:"open"`
}

// BuildGrowthArea builds the brief for opts.Area of opts.ProductID. A missing
// product or an unknown area id is a *GrowthUsageError.
func BuildGrowthArea(homePath string, opts GrowthOptions) (GrowthAreaBrief, error) {
	areaID := strings.TrimSpace(opts.Area)
	if strings.TrimSpace(opts.ProductID) == "" {
		return GrowthAreaBrief{}, &GrowthUsageError{"--area requires --product"}
	}
	cat := opts.catalog
	if cat == nil {
		loaded, err := loadGrowthCatalog(homePath)
		if err != nil {
			return GrowthAreaBrief{}, fmt.Errorf("growth catalog: %w", err)
		}
		cat = loaded
	}
	area, ok := cat.area(areaID)
	if !ok {
		msg := fmt.Sprintf("unknown area %q", areaID)
		if near := cat.nearAreas(areaID); len(near) > 0 {
			msg += "; did you mean " + strings.Join(near, ", ") + "?"
		}
		return GrowthAreaBrief{}, &GrowthUsageError{msg}
	}
	opts.catalog = cat
	opts = normalizeGrowthOptions(opts)
	if err := opts.Validate(); err != nil {
		return GrowthAreaBrief{}, err
	}
	world, err := loadGrowthWorld(homePath, opts)
	if err != nil {
		return GrowthAreaBrief{}, err
	}
	model := world.build(opts)
	app := model.Apps[0]
	ctx := growthCtx{opts: opts, cat: cat}
	audit := map[string]GrowthAudit{}
	for _, a := range app.Audit {
		audit[a.AreaID] = a
	}
	row := audit[areaID]
	b := GrowthAreaBrief{
		SchemaVersion: GrowthAreaSchemaVersion, GeneratedAt: model.GeneratedAt, AsOf: model.AsOf, Boundary: model.Boundary, KnownBy: model.KnownBy,
		ProductID: app.ProductID, Name: app.Name, Profile: app.Profile, Audit: row,
		Needs: []GrowthAreaRef{}, Unblocks: []GrowthAreaRef{}, Hypotheses: GrowthAreaBriefHyp{Open: app.Hypotheses.Open},
	}
	b.Area = GrowthBriefArea{
		ID: area.ID, Number: cat.byID[area.ID] + 1, Group: area.Group, Title: row.Title, Question: row.Question,
		Forms: row.Forms, Inputs: []string{}, Applies: map[string][]string{}, Needs: append([]string{}, area.Needs...),
		Branch: row.Branch, Skills: row.Skills,
	}
	for dim, v := range area.Applies {
		b.Area.Applies[dim] = append([]string{}, v...)
	}
	var record []string
	for _, s := range ctx.forms(app.Profile, area) {
		b.Area.Inputs = appendUnique(b.Area.Inputs, s.Inputs...)
		record = appendUnique(record, s.record...)
	}
	ref := func(id string) GrowthAreaRef {
		return GrowthAreaRef{AreaID: id, Title: audit[id].Title, Status: audit[id].Status}
	}
	for _, n := range area.Needs {
		b.Needs = append(b.Needs, ref(n))
	}
	for _, id := range cat.dependents(area.ID) {
		if growthApplies(audit[id].Status) {
			b.Unblocks = append(b.Unblocks, ref(id))
		}
	}
	b.Methods, b.MethodProblems = growthAreaMethods(homePath, world, area.ID, ctx.opts.Now)
	b.Record = fmt.Sprintf("Record what you find as a learned fact with area: %s (at, fact, evidence_ref) in the product contract, then run compound product import <product.yaml>.", area.ID)
	if len(record) > 0 {
		b.Record += " This area also reads " + strings.Join(record, ", ") + " from the product contract."
	}
	return b, nil
}

func growthAreaMethods(homePath string, world *growthWorld, areaID string, now time.Time) ([]GrowthAreaMethod, []string) {
	cat, err := finding.LoadFacetCatalog(homePath)
	problems := cat.Problems()
	if err != nil {
		problems = append(problems, err.Error())
	}
	entries, readProblems := finding.LoadKnowledge(homePath, cat)
	states := finding.KnowledgeStates(entries, cat, now)
	var methods []GrowthAreaMethod
	for _, note := range entries {
		k := note.Knowledge
		state := states[note.ID]
		if k.Kind != finding.KindMethod || !state.Current() || !containsString(k.Facets["area"], areaID) {
			continue
		}
		if dim, scope := finding.ScopeParts(k.Scope); scope != "" {
			group, _ := growthProductGroup(world.all, scope, true)
			if dim != "product" || group != world.groups[0] {
				continue
			}
		}
		rule, _, _ := strings.Cut(finding.DisplayText(note.Body), " Evidence:")
		methods = append(methods, GrowthAreaMethod{
			Products: k.Facets["product"], ID: note.ID, Rule: rule, Grade: growthMethodGrade(k.Source), Held: state.Held, Missed: state.Missed,
			Status: state.Status, ReviewDue: state.ReviewDue, DisputedBy: state.DisputedBy, DisputedMore: state.DisputedMore,
		})
	}
	return methods, append(problems, readProblems...)
}

func growthMethodGrade(source string) string {
	prefix, _, found := strings.Cut(source, ":")
	if found {
		switch strings.TrimSpace(prefix) {
		case "law", "experiment", "benchmark":
			return strings.TrimSpace(prefix)
		case "own tests", "own-tests":
			return "own-tests"
		}
	}
	return "ungraded"
}

// dependents lists, in catalog order, the areas that need any of ids directly
// or through other areas. An area in ids that needs another one is listed.
func (c *growthAreaCatalog) dependents(ids ...string) []string {
	seen := map[string]bool{}
	changed := true
	for changed {
		changed = false
		for _, a := range c.Areas {
			if seen[a.ID] {
				continue
			}
			for _, n := range a.Needs {
				if containsString(ids, n) || seen[n] {
					seen[a.ID] = true
					changed = true
					break
				}
			}
		}
	}
	var out []string
	for _, a := range c.Areas {
		if seen[a.ID] {
			out = append(out, a.ID)
		}
	}
	return out
}

// nearAreas suggests up to three area ids close to a mistyped one.
func (c *growthAreaCatalog) nearAreas(q string) []string { return c.nearIDs(q, false) }

// hasAreaOrGroup reports whether id names a catalog area or group.
func (c *growthAreaCatalog) hasAreaOrGroup(id string) bool {
	_, area := c.byID[id]
	_, group := c.groupIdx[id]
	return area || group
}

// nearIDs suggests up to three area ids close to a mistyped one, and group
// ids too when groups is set.
func (c *growthAreaCatalog) nearIDs(q string, groups bool) []string {
	q = strings.ToLower(strings.TrimSpace(q))
	type cand struct {
		id   string
		dist int
	}
	var cands []cand
	consider := func(id, short string) {
		d := min(growthEditDistance(q, id), growthEditDistance(q, short))
		if q != "" && (strings.Contains(id, q) || strings.HasSuffix(id, "_"+q)) {
			d = 0
		}
		if d <= 3 {
			cands = append(cands, cand{id, d})
		}
	}
	if groups {
		for _, g := range c.Groups {
			consider(g.ID, g.ID)
		}
	}
	for _, a := range c.Areas {
		consider(a.ID, strings.TrimPrefix(a.ID, a.Group+"_"))
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].dist < cands[j].dist })
	var out []string
	for i := 0; i < len(cands) && i < 3; i++ {
		out = append(out, cands[i].id)
	}
	return out
}

func growthEditDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// RenderGrowthAreaText prints the brief in about ten lines.
func RenderGrowthAreaText(w io.Writer, b GrowthAreaBrief) {
	a := b.Audit
	fmt.Fprintf(w, "# %s: %s [%s] (as of %s)\n", b.Area.Title, b.Name, b.ProductID, b.AsOf)
	fmt.Fprintf(w, "question: %s\n", b.Area.Question)
	fmt.Fprintf(w, "status: %s (%s). %s\n", a.Status, a.Basis, a.Summary)
	if a.Reason != "" && a.Reason != a.Summary {
		fmt.Fprintf(w, "reason: %s\n", a.Reason)
	}
	if len(b.Area.Forms) > 0 {
		fmt.Fprintf(w, "forms: %s\n", strings.Join(b.Area.Forms, "; "))
	}
	if len(b.Needs) > 0 {
		fmt.Fprintf(w, "needs first: %s\n", growthRefs(b.Needs, 0))
	}
	if len(b.Unblocks) > 0 {
		fmt.Fprintf(w, "unblocks: %s\n", growthRefs(b.Unblocks, growthBriefMaxRefs))
	}
	skills := "none"
	if len(b.Area.Skills) > 0 {
		skills = strings.Join(b.Area.Skills, ", ") + " (optional complements)"
	}
	fmt.Fprintf(w, "branch: %s; skills: %s\n", b.Area.Branch, skills)
	if len(b.Methods) > 0 {
		fmt.Fprintln(w, "Checked methods")
		for _, method := range b.Methods {
			fmt.Fprintf(w, "- %s [%s, held in %d of %d own tests] (%s)",
				method.Rule, method.Grade, method.Held, method.Held+method.Missed, method.ID)
			if len(method.Products) > 0 {
				fmt.Fprintf(w, " [product: %s]", strings.Join(method.Products, ", "))
			}
			if method.ReviewDue != "" {
				fmt.Fprintf(w, " [review was due %s]", method.ReviewDue)
			}
			if len(method.DisputedBy) > 0 {
				fmt.Fprintf(w, " [disputed by %s", strings.Join(method.DisputedBy, ", "))
				if method.DisputedMore > 0 {
					fmt.Fprintf(w, " and %d more", method.DisputedMore)
				}
				fmt.Fprint(w, "]")
			}
			fmt.Fprintln(w)
		}
	}
	for _, problem := range b.MethodProblems {
		fmt.Fprintf(w, "method note problem: %s\n", problem)
	}
	fmt.Fprintf(w, "next move: %s\n", a.NextMove)
	fmt.Fprintf(w, "record: %s\n", b.Record)
}

// growthBriefMaxRefs caps the areas the text brief names on its unblocks line.
const growthBriefMaxRefs = 4

// growthRefs lists refs as "title (status)". Past limit, when limit is above
// zero, it counts the rest instead of naming them.
func growthRefs(refs []GrowthAreaRef, limit int) string {
	shown := refs
	if limit > 0 && len(refs) > limit {
		shown = refs[:limit]
	}
	parts := make([]string, 0, len(shown))
	for _, r := range shown {
		parts = append(parts, fmt.Sprintf("%s (%s)", r.Title, r.Status))
	}
	s := strings.Join(parts, ", ")
	if rest := len(refs) - len(shown); rest > 0 {
		s += fmt.Sprintf(" and %d more", rest)
	}
	return s
}

// RenderGrowthText prints the whole projection: one line per app with its
// status counts and focus, one line with measured/judged per group, and the
// first next move.
func RenderGrowthText(w io.Writer, model Growth) {
	fmt.Fprintf(w, "# product growth (as of %s, %d-day window)\n", model.AsOf, model.WindowDays)
	fmt.Fprintf(w, "catalog: %d groups, %d areas", model.Catalog.Groups, model.Catalog.Areas)
	if model.Catalog.Overlay != "" {
		fmt.Fprintf(w, ", overlay %s", model.Catalog.Overlay)
	}
	if model.Catalog.OverlayError != "" {
		fmt.Fprintf(w, ", overlay not applied: %s", model.Catalog.OverlayError)
	}
	fmt.Fprintf(w, "\napps: %d, without data: %d\n", model.Portfolio.AppCount, len(model.Portfolio.AppsWithoutData))
	focus := map[string]string{}
	for _, al := range model.Portfolio.Allocation {
		focus[al.ProductID] = al.Focus
	}
	groupOf := map[string]string{}
	for _, a := range model.Areas {
		groupOf[a.ID] = a.Group
	}
	for _, app := range model.Apps {
		proceeds := "n/a"
		if k := app.Kpis["proceeds_usd"]; k.HasData && k.Value != nil {
			proceeds = fmt.Sprintf("$%.2f", *k.Value)
			if k.WindowStart != "" && k.WindowEnd != "" {
				proceeds += fmt.Sprintf(" (%s to %s)", k.WindowStart, k.WindowEnd)
			}
		}
		c := app.Coverage
		fmt.Fprintf(w, "%s [%s]: measured %d, partial %d, stale %d, blind %d, n/a %d, not on file %d, set aside %d; %dd proceeds %s; focus %s\n",
			app.Name, app.ProductID, c.Measured, c.Partial, c.Stale, c.Blind, c.NotApplicable, c.Unknown, c.Deferred, model.WindowDays, proceeds, focus[app.ProductID])
		for _, s := range app.Freshness.Sources {
			if s.ExpectedLatest == "" {
				continue
			}
			if s.PipelineLagDays > growthPipelineLagGraceDays {
				fmt.Fprintf(w, "  LATE %s: numbers stop at %s; the source normally has %s by now, so this copy is %d days behind. Days after %s are unknown, not zero: no reading of a change from them.\n",
					s.Source, s.LatestDate, s.ExpectedLatest, s.PipelineLagDays, s.LatestDate)
				continue
			}
			fmt.Fprintf(w, "  data: %s through %s (the source itself runs %d days behind; this copy is %d days behind it)\n",
				s.Source, s.LatestDate, s.SourceLagDays, s.PipelineLagDays)
		}
		if app.FunnelLens != nil && app.FunnelLens.Buyers != nil {
			fmt.Fprintf(w, "  buyers: %s\n", growthBuyersLine(app.FunnelLens.WindowStart, app.FunnelLens.WindowEnd, *app.FunnelLens.Buyers))
		}
		measured, judged := map[string]int{}, map[string]int{}
		for _, a := range app.Audit {
			switch a.Status {
			case GrowthNotApplicable, GrowthDeferred, GrowthUnknown:
				continue
			case GrowthMeasured:
				measured[groupOf[a.AreaID]]++
			}
			judged[groupOf[a.AreaID]]++
		}
		parts := make([]string, 0, len(model.Groups))
		for _, g := range model.Groups {
			if judged[g.ID] == 0 {
				parts = append(parts, g.ID+" -")
				continue
			}
			parts = append(parts, fmt.Sprintf("%s %d/%d", g.ID, measured[g.ID], judged[g.ID]))
		}
		fmt.Fprintf(w, "  groups: %s\n", strings.Join(parts, ", "))
		if len(app.NextMoves) > 0 {
			m := app.NextMoves[0]
			fmt.Fprintf(w, "  next: %s (%s): %s\n", m.Title, m.Kind, m.Brief)
		}
	}
	if model.FunnelBoard != nil {
		for _, row := range model.FunnelBoard.Apps {
			for _, step := range row.Transitions {
				if step.ComparisonNote != "" {
					fmt.Fprintf(w, "%s (%s): %s\n", row.Name, growthStepPeople[step.To], step.ComparisonNote)
				}
			}
		}
	}
}

func growthBuyersLine(from, to string, b GrowthLensBuyers) string {
	rate := ""
	if b.MainPer100 != nil {
		rate = fmt.Sprintf(", %s per 100 new downloads", growthNum(*b.MainPer100))
	}
	var other []string
	for _, p := range b.Products {
		if !p.Main && p.BuyersNet != 0 {
			other = append(other, fmt.Sprintf("%s %s", p.ProductID, growthNum(p.BuyersNet)))
		}
	}
	others := "none"
	if len(other) > 0 {
		others = strings.Join(other, ", ")
	}
	return fmt.Sprintf("%s to %s, %s %s (counted as purchases%s); other products %s; all products %s",
		from, to, strings.Join(b.MainProducts, ", "), growthNum(b.Main), rate, others, growthNum(b.Total))
}
