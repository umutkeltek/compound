package product

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/mem"
)

const pdlaw2Product = "product:harbor"

var pdlaw2SetFacts = []string{"surfaces", "channels"}

var pdlaw2ExactFacts = []string{"positioning", "privacy_posture", "taste.standards", "deploys_to", "deploy_method", "deploy_command", "release_bundle_id", "release_app_store_connect_app_id"}

type pdlaw2Slot struct {
	object  string
	status  string
	claimID string
}

type pdlaw2Record struct {
	slots       map[string]pdlaw2Slot
	aliases     []string
	identifiers []string
	owner       string
	found       bool
}

type pdlaw2ImportModel struct {
	facts       map[string]string
	sets        map[string][]string
	aliases     []string
	identifiers []string
	owner       string
	contested   map[string]string
}

func pdlaw2Union(sets ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, set := range sets {
		for _, v := range set {
			v = strings.TrimSpace(v)
			if v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	slices.Sort(out)
	return out
}

func pdlaw2Refs(surfaces []Surface) []string {
	var out []string
	for _, s := range surfaces {
		out = append(out, s.Ref)
	}
	return pdlaw2Union(out)
}

func pdlaw2SplitObject(object string) []string {
	return pdlaw2Union(strings.Split(object, ","))
}

func (m *pdlaw2ImportModel) curated(t *testing.T, b Bundle) {
	p := b.Product
	m.facts["positioning"] = p.Positioning
	m.facts["privacy_posture"] = p.PrivacyPosture
	m.facts["taste.standards"] = pdlawJSON(t, p.TasteProfile.Standards)
	m.sets["surfaces"] = pdlaw2Refs(p.Surfaces)
	m.sets["channels"] = pdlaw2Union(p.Channels)
	m.aliases = pdlaw2Union([]string{p.Name}, p.Aliases)
	m.identifiers = pdlaw2Union([]string{p.ID}, pdlaw2Refs(p.Surfaces))
	m.owner = p.OwnerEntity
}

func (m *pdlaw2ImportModel) contract(b Bundle) {
	p := b.Product
	visibleSurfaces := m.sets["surfaces"]
	if m.contested["surfaces"] != "" {
		visibleSurfaces = nil
	}
	for predicate, value := range map[string]string{"positioning": p.Positioning, "privacy_posture": p.PrivacyPosture} {
		if m.contested[predicate] == "" && strings.TrimSpace(m.facts[predicate]) == "" {
			m.facts[predicate] = value
		}
	}
	merged := pdlaw2Union(visibleSurfaces, pdlaw2Refs(p.Surfaces))
	if m.contested["surfaces"] == "" {
		m.sets["surfaces"] = merged
	}
	if m.contested["channels"] == "" {
		m.sets["channels"] = pdlaw2Union(m.sets["channels"], p.Channels)
	}
	m.aliases = pdlaw2Union(m.aliases, []string{p.Name}, p.Aliases)
	m.identifiers = pdlaw2Union(m.identifiers, []string{p.ID}, merged)
	if strings.TrimSpace(m.owner) == "" {
		m.owner = p.OwnerEntity
	}
	owned := map[string]string{
		"release_bundle_id":                p.ReleaseIdentity.BundleID,
		"release_app_store_connect_app_id": p.ReleaseIdentity.AppStoreConnectAppID,
	}
	if strings.TrimSpace(p.Deployment.Place) != "" {
		owned["deploys_to"] = p.Deployment.Place
		owned["deploy_method"] = p.Deployment.Method
		owned["deploy_command"] = p.Deployment.Command
	}
	for predicate, value := range owned {
		if v := strings.TrimSpace(value); v != "" && m.contested[predicate] == "" {
			m.facts[predicate] = v
		}
	}
}

func pdlaw2ReadRecord(t *testing.T, store *mem.Store) pdlaw2Record {
	t.Helper()
	view, err := store.CurrentView()
	if err != nil {
		t.Fatal(err)
	}
	rec := pdlaw2Record{slots: map[string]pdlaw2Slot{}}
	for _, pos := range view.Positions() {
		if pos.Entity == pdlaw2Product && (pos.Status == "active" || pos.Status == "contested") {
			rec.slots[pos.Predicate] = pdlaw2Slot{object: pos.ActiveObject, status: pos.Status, claimID: pos.ActiveClaimID}
		}
	}
	entities, err := store.Entities()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entities {
		if e.Slug == pdlaw2Product {
			rec.found = true
			rec.aliases = pdlaw2Union(e.Aliases)
			rec.identifiers = pdlaw2Union(e.Identifiers)
			rec.owner = e.Parent
		}
	}
	return rec
}

func pdlaw2CompareRecord(c *pdlawCase, history []string, m *pdlaw2ImportModel, got pdlaw2Record) {
	c.t.Helper()
	fail := func(format string, args ...any) {
		c.t.Helper()
		c.fatalf("after %s: "+format, append([]any{strings.Join(history, " -> ")}, args...)...)
	}
	for predicate, claimID := range m.contested {
		if slot := got.slots[predicate]; slot.status != "contested" || slot.claimID != claimID {
			fail("the contested %s fact reads %s on claim %s; a contract leaves a fact under review untouched (want contested on %s)", predicate, slot.status, slot.claimID, claimID)
		}
	}
	for _, predicate := range pdlaw2ExactFacts {
		if m.contested[predicate] != "" {
			continue
		}
		if want, have := strings.TrimSpace(m.facts[predicate]), strings.TrimSpace(got.slots[predicate].object); want != have {
			fail("%s reads %q; want %q", predicate, have, want)
		}
	}
	for _, predicate := range pdlaw2SetFacts {
		if m.contested[predicate] != "" {
			continue
		}
		if want, have := m.sets[predicate], pdlaw2SplitObject(got.slots[predicate].object); !slices.Equal(want, have) {
			fail("%s reads %v; want %v: an import adds members and never removes one", predicate, have, want)
		}
	}
	if !got.found && m.owner == "" {
		return
	}
	if !slices.Equal(got.aliases, m.aliases) || !slices.Equal(got.identifiers, m.identifiers) || got.owner != m.owner {
		fail("the product entity reads aliases %v identifiers %v owner %q; want aliases %v identifiers %v owner %q", got.aliases, got.identifiers, got.owner, m.aliases, m.identifiers, m.owner)
	}
}

func pdlaw2CuratedBundle(c *pdlawCase) Bundle {
	surfaces := []Surface{{ID: "app-store", Kind: "app_store", Ref: c.pick("appstore:com.example.harbor.legacy", "appstore:900100")}}
	if c.coin() {
		surfaces = append(surfaces, Surface{ID: "site", Kind: "web", Ref: c.pick("https://harbor.example.invalid", "https://tides.example.invalid")})
	}
	return Bundle{
		SchemaVersion: SchemaVersion,
		Product: Product{
			ID:             pdlaw2Product,
			Name:           c.pick("Harbor", "Harbor Tides"),
			OwnerEntity:    c.pick("", "project:harbor", "owner:team-b"),
			Aliases:        []string{c.pick("Tide Book", "Moon Planner", " Tide Book ")},
			Surfaces:       surfaces,
			Channels:       []string{c.pick("app_store", "landing_page"), c.pick("newsletter", "app_store")},
			Positioning:    c.pick("Tide planner for anglers.", "Moon and tide calendar; one-time unlock.", " Tide planner for anglers. "),
			PrivacyPosture: c.pick("local_first", "on_device_only"),
			TasteProfile:   TasteProfile{Standards: []string{"Keep guidance readable."}},
		},
		EvidenceRefs: []string{"fixture:curated"},
	}
}

func pdlaw2ContractYAML(c *pdlawCase) string {
	var b strings.Builder
	b.WriteString("schema_version: 1\nproject:\n  slug: harbor\n  name: " + c.pick("Harbor", "Harbor Pro", "Harbor Tides") + "\n  class: product\n  status: live\n")
	if owner := c.pick("", "operator", "team-c"); owner != "" {
		b.WriteString("  owner: " + owner + "\n")
	}
	if notes := c.pick("", "Backend pipeline that publishes a static artifact.", "Repository for the tide app."); notes != "" {
		b.WriteString("  notes: " + notes + "\n")
	}
	if c.coin() {
		b.WriteString("  aliases:\n    - " + c.pick("Harbor Lite", "Tide Book", "HB") + "\n")
	}
	b.WriteString("source:\n  authority:\n    host: " + c.pick("workstation", "build-box") + "\n    path: /workspace/harbor\n")
	if c.coin() {
		b.WriteString("    repo: " + c.pick("https://example.invalid/harbor.git", "https://example.invalid/tides.git") + "\n")
	}
	b.WriteString("runtime:\n")
	if c.coin() {
		b.WriteString("  authority: " + c.pick("build-host", "edge-host") + "\n")
	}
	if c.coin() {
		b.WriteString("  urls:\n    - " + c.pick("https://harbor.example.invalid", "https://app.example.invalid") + "\n")
	}
	b.WriteString("  deployment:\n    method: " + c.pick("launchd_in_place_repo", "container") + "\n    command: " + c.pick("make deploy", "make ship") + "\n")
	if class := c.pick("", "appdata", "secrets"); class != "" {
		b.WriteString("data:\n  classification: " + class + "\n")
	}
	if c.coin() {
		b.WriteString("release_identity:\n  bundle_id: " + c.pick("com.example.harbor", "com.example.tides") + "\n")
		if c.coin() {
			b.WriteString("  app_store_connect_app_id: \"" + c.pick("900100", "900200") + "\"\n")
		}
	}
	return b.String()
}

func pdlaw2Contest(t *testing.T, store *mem.Store, predicate string, now time.Time) (string, bool) {
	t.Helper()
	claim, ok, err := store.CurrentClaim(pdlaw2Product, predicate)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return "", false
	}
	if _, err := store.ReduceConcurrence(mem.ConcurrenceProbe{ID: "probe:law-" + predicate, ClaimID: claim.ID, Content: claim.Object, Lanes: []string{"lane-a"}, Threshold: 1}, []mem.ConcurrenceAnswer{{Lane: "lane-a", Verdict: mem.ConcurrenceVerdictDisagree, Summary: "the record moved"}}, now); err != nil {
		t.Fatal(err)
	}
	return claim.ID, true
}

func pdlaw2SameRecord(a, b pdlaw2Record) bool {
	if a.found != b.found || a.owner != b.owner || !slices.Equal(a.aliases, b.aliases) || !slices.Equal(a.identifiers, b.identifiers) || len(a.slots) != len(b.slots) {
		return false
	}
	for predicate, slot := range a.slots {
		other := b.slots[predicate]
		if other.status != slot.status || other.claimID != slot.claimID || !slices.Equal(pdlaw2SplitObject(other.object), pdlaw2SplitObject(slot.object)) {
			return false
		}
	}
	return true
}

func pdlaw2RandomPlan(c *pdlawCase, steps int) []string {
	plan := make([]string, steps)
	for i := range plan {
		plan[i] = pdlawPickOf(c, "curated", "curated", "contest", "contract", "contract", "contract again", "contract again")
	}
	return plan
}

func pdlaw2RunImportHistory(c *pdlawCase, plan []string) {
	t := c.t
	home := t.TempDir()
	store, err := mem.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	model := &pdlaw2ImportModel{facts: map[string]string{}, sets: map[string][]string{}, contested: map[string]string{}}
	var history []string
	now := tProduct
	contractPath := filepath.Join(t.TempDir(), "project.yaml")
	for _, op := range plan {
		now = now.Add(time.Minute)
		switch {
		case op == "curated" && len(model.contested) == 0:
			b := pdlaw2CuratedBundle(c)
			history = append(history, "curated("+pdlawJSON(t, b.Product)+")")
			if _, err := Apply(home, store, b, "harbor.yaml", now); err != nil {
				c.fatalf("after %s: the curated import failed: %v", strings.Join(history, " -> "), err)
			}
			model.curated(t, b)
		case op == "contest":
			predicate := c.pick("positioning", "surfaces", "channels", "privacy_posture")
			if model.contested[predicate] != "" {
				continue
			}
			claimID, ok := pdlaw2Contest(t, store, predicate, now)
			if !ok {
				continue
			}
			history = append(history, "contest("+predicate+")")
			model.contested[predicate] = claimID
		case strings.HasPrefix(op, "contract"):
			text := pdlaw2ContractYAML(c)
			pdlawWrite(t, contractPath, []byte(text))
			bundle, err := LoadProjectContractBundle(contractPath, "")
			if err != nil {
				c.fatalf("generated contract %q did not load: %v", text, err)
			}
			history = append(history, "contract("+pdlawJSON(t, text)+")")
			if _, err := Apply(home, store, bundle, "project.yaml", now); err != nil {
				c.fatalf("after %s: the contract import failed: %v", strings.Join(history, " -> "), err)
			}
			model.contract(bundle)
			if op == "contract again" {
				once := pdlaw2ReadRecord(t, store)
				now = now.Add(time.Minute)
				if _, err := Apply(home, store, bundle, "project.yaml", now); err != nil {
					c.fatalf("after %s: the repeated contract import failed: %v", strings.Join(history, " -> "), err)
				}
				history = append(history, "same contract again")
				if twice := pdlaw2ReadRecord(t, store); !pdlaw2SameRecord(once, twice) {
					c.fatalf("after %s: importing the same contract twice differs from once: once %+v, twice %+v", strings.Join(history, " -> "), once, twice)
				}
			}
		default:
			continue
		}
		pdlaw2CompareRecord(c, history, model, pdlaw2ReadRecord(t, store))
	}
}

func TestLaw_ProjectContract_ImportAddsAndNeverRemovesCuratedFacts(t *testing.T) {
	c := pdlawStart(t)
	pdlaw2RunImportHistory(c, []string{"contract", "curated", "contract again", "contest", "contract again"})
	for i := 0; i < c.iterations(1); i++ {
		pdlaw2RunImportHistory(c, pdlaw2RandomPlan(c, 3))
	}
}
