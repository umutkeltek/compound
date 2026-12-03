package product

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"compound/internal/mem"
	"compound/internal/sourceobs"
)

const (
	ProductPageSchemaVersion = "product_page.v1"
	PageNoneYet              = "none yet"
	pageConfigFile           = "product-page.json"
	pageDefaultOwner         = "chief of staff"
	pageMaxText              = 110
)

type PageField struct {
	Value  string `json:"value"`
	Source string `json:"source,omitempty"`
	Date   string `json:"date,omitempty"`
}

type PageNumber struct {
	Role   string    `json:"role"`
	What   string    `json:"what"`
	Table  PageField `json:"table"`
	Latest PageField `json:"latest"`
}

type ProductPage struct {
	SchemaVersion string       `json:"schema_version"`
	Query         string       `json:"query"`
	Status        string       `json:"status"`
	Next          string       `json:"next,omitempty"`
	ProductID     string       `json:"product_id,omitempty"`
	Name          string       `json:"name,omitempty"`
	Names         []string     `json:"names,omitempty"`
	Owner         PageField    `json:"owner"`
	Stage         PageField    `json:"stage"`
	NextStep      PageField    `json:"next_step"`
	Numbers       []PageNumber `json:"numbers"`
	OpenWork      []PageField  `json:"open_work"`
	OpenWorkMore  int          `json:"open_work_more"`
	Tries         []PageField  `json:"tries_in_flight"`
	Shipped       []PageField  `json:"shipped"`
	Learned       []PageField  `json:"learned"`
	Release       PageField    `json:"release"`
	NotRead       []string     `json:"not_read,omitempty"`
	GeneratedAt   string       `json:"generated_at"`
}

type PageConfig struct {
	OwnerDefault PageField            `json:"owner_default"`
	Owners       map[string]PageField `json:"owners,omitempty"`
	WorkList     string               `json:"work_list"`
	Due          string               `json:"due"`
	Tries        string               `json:"tries"`
	MainNumbers  string               `json:"main_numbers"`
	Customers    string               `json:"customers_dir"`
	Dossiers     string               `json:"dossiers_dir"`
	MemoryTree   string               `json:"memory_tree"`
	ExtraNames   map[string][]string  `json:"extra_names,omitempty"`
}

type PageOptions struct {
	Now    time.Time
	Config *PageConfig

	growth  func(homePath string, opts GrowthOptions) (Growth, error)
	release func(homePath string, productIDs []string, now time.Time) (sourceobs.ReleaseObservationsReport, error)
}

func LoadPageConfig(homePath string) (PageConfig, error) {
	var cfg PageConfig
	blob, err := os.ReadFile(filepath.Join(homePath, "config", pageConfigFile))
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(blob, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", pageConfigFile, err)
	}
	return cfg, nil
}

type pageNames struct {
	keys map[string]bool
	res  []*regexp.Regexp
}

func (n pageNames) has(name string) bool {
	k := identityKey(name)
	return k != "" && n.keys[k]
}

func (n pageNames) cell(value string) bool {
	for _, part := range strings.Split(value, ",") {
		if n.has(part) {
			return true
		}
	}
	return false
}

func (n pageNames) mentions(text string) bool {
	for _, re := range n.res {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

func newPageNames(names []string) pageNames {
	out := pageNames{keys: map[string]bool{}}
	for _, name := range names {
		k := identityKey(name)
		if k == "" || out.keys[k] {
			continue
		}
		out.keys[k] = true
		if len(k) < 4 {
			continue
		}
		var b strings.Builder
		b.WriteString(`(?i)(?:^|[^a-z0-9])`)
		for i, r := range k {
			if i > 0 {
				b.WriteString(`[-_ .]?`)
			}
			b.WriteRune(r)
		}
		b.WriteString(`(?:$|[^a-z0-9])`)
		out.res = append(out.res, regexp.MustCompile(b.String()))
	}
	return out
}

func BuildProductPage(homePath string, store *mem.Store, query string, opts PageOptions) (ProductPage, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	page := ProductPage{
		SchemaVersion: ProductPageSchemaVersion,
		Query:         strings.TrimSpace(query),
		GeneratedAt:   opts.Now.UTC().Format(time.RFC3339),
		Numbers:       []PageNumber{},
		OpenWork:      []PageField{},
		Tries:         []PageField{},
		Shipped:       []PageField{},
		Learned:       []PageField{},
	}
	where, err := Where(store, page.Query)
	if err != nil {
		return page, err
	}
	switch where.Status {
	case WhereUnresolved:
		page.Status, page.Next = "unresolved", where.Next
		return page, nil
	case WhereAmbiguous:
		page.Status, page.Next = "ambiguous", where.Next
		return page, nil
	}
	page.Status = "ok"
	page.ProductID = firstNonEmptyPage(where.GroupID, where.ProductID)

	cfg := PageConfig{}
	if opts.Config != nil {
		cfg = *opts.Config
	} else if loaded, err := LoadPageConfig(homePath); err == nil {
		cfg = loaded
	} else {
		page.NotRead = append(page.NotRead, "config/"+pageConfigFile+": "+plainReadError(err))
	}

	members := map[string]bool{}
	for _, m := range where.Members {
		members[m] = true
	}
	if page.ProductID != "" {
		members[page.ProductID] = true
	}
	var names []string
	var ownerOfRecord string
	entities, err := store.Entities()
	if err != nil {
		return page, err
	}
	for _, e := range entities {
		if !members[e.Slug] {
			continue
		}
		names = append(names, e.Slug)
		names = append(names, e.Aliases...)
		if e.Slug == page.ProductID {
			if len(e.Aliases) > 0 {
				page.Name = e.Aliases[0]
			}
			ownerOfRecord = e.Parent
		}
	}
	for m := range members {
		names = append(names, m)
	}
	extraKeys := make([]string, 0, len(cfg.ExtraNames))
	for key := range cfg.ExtraNames {
		extraKeys = append(extraKeys, key)
	}
	sort.Strings(extraKeys)
	for grew := true; grew; {
		grew = false
		for _, key := range extraKeys {
			if newPageNames(names).has(key) {
				known := newPageNames(names)
				for _, extra := range cfg.ExtraNames[key] {
					if !known.has(extra) {
						names = append(names, extra)
						grew = true
					}
				}
			}
		}
	}
	if page.Name == "" {
		page.Name = strings.TrimPrefix(page.ProductID, "product:")
	}
	pn := newPageNames(names)
	page.Names = uniqueSorted(names)

	view, err := store.CurrentView()
	if err != nil {
		return page, err
	}
	facts := map[string]map[string]mem.Claim{}
	for _, c := range view.Claims() {
		if !members[c.Entity] {
			continue
		}
		if facts[c.Entity] == nil {
			facts[c.Entity] = map[string]mem.Claim{}
		}
		if prior, seen := facts[c.Entity][c.Predicate]; !seen || c.Seq > prior.Seq {
			facts[c.Entity][c.Predicate] = c
		}
	}

	page.Owner = pageOwner(cfg, pn, ownerOfRecord)
	page.Stage = pageStage(facts, page.ProductID, where.Surfaces)

	rows, rowsFile := readWorkList(cfg.WorkList, pn, &page)
	dues := readDue(cfg.Due, pn, &page)
	page.OpenWork, page.OpenWorkMore = pageOpenWork(rows, rowsFile, dues)

	growthApp, growthErr := pageGrowthApp(homePath, opts, pn, 28)
	page.NextStep = pageNextStep(rows, rowsFile, dues, growthApp)
	page.Numbers = pageNumbers(homePath, opts, cfg.MainNumbers, pn, growthApp, growthErr, &page)

	page.Tries, page.Shipped = readTries(cfg.Tries, pn, &page)
	page.Learned = pageLearned(cfg, facts, pn, &page)
	page.Release = pageRelease(homePath, opts, where.Members, page.ProductID, &page)
	return page, nil
}

func pageOwner(cfg PageConfig, pn pageNames, ownerOfRecord string) PageField {
	for key, owner := range cfg.Owners {
		if pn.has(key) && strings.TrimSpace(owner.Value) != "" {
			return owner
		}
	}
	owner := cfg.OwnerDefault
	if strings.TrimSpace(owner.Value) == "" {
		owner = PageField{Value: pageDefaultOwner, Source: "page default (no owner named in config)"}
	}
	if ownerOfRecord != "" {
		owner.Source = strings.TrimSpace(owner.Source + "; ledger owner of record: " + ownerOfRecord)
	}
	return owner
}

func pageStage(facts map[string]map[string]mem.Claim, productID string, surfaces []string) PageField {
	order := []string{productID}
	for entity := range facts {
		if entity != productID {
			order = append(order, entity)
		}
	}
	sort.Strings(order[1:])
	for _, entity := range order {
		if c, ok := facts[entity]["essence.stage"]; ok && c.Object != "" && c.Object != EssenceUnknown {
			return PageField{Value: c.Object, Source: "product ledger, " + entity + " essence.stage", Date: claimDate(c)}
		}
	}
	for _, s := range surfaces {
		if !filepath.IsAbs(s) {
			continue
		}
		path := filepath.Join(s, "project.yaml")
		blob, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var doc struct {
			Captured string `yaml:"captured"`
			Project  struct {
				Status string `yaml:"status"`
			} `yaml:"project"`
		}
		if yaml.Unmarshal(blob, &doc) != nil || strings.TrimSpace(doc.Project.Status) == "" {
			continue
		}
		date := strings.TrimSpace(doc.Captured)
		if date == "" {
			date = fileDate(path)
		}
		return PageField{Value: doc.Project.Status, Source: shortPath(path) + " project.status", Date: date}
	}
	return PageField{Value: PageNoneYet}
}

func claimDate(c mem.Claim) string {
	return dateOnly(firstNonEmptyPage(c.ValidFrom, c.CreatedAt))
}

type workRow struct {
	Key, Section, What, State, Next string
}

var workSections = []string{"Running", "Ready", "Waiting"}

func readWorkList(path string, pn pageNames, page *ProductPage) ([]workRow, string) {
	if strings.TrimSpace(path) == "" {
		return nil, ""
	}
	path = expandHome(path)
	f, err := os.Open(path)
	if err != nil {
		page.NotRead = append(page.NotRead, shortPath(path)+": "+plainReadError(err))
		return nil, path
	}
	defer f.Close()
	var rows []workRow
	section := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "## ") {
			section = ""
			heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			for _, s := range workSections {
				if strings.HasPrefix(heading, s) {
					section = s
				}
			}
			continue
		}
		if section == "" || !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 7 {
			continue
		}
		key := strings.TrimSpace(cells[1])
		if key == "Key" || strings.HasPrefix(key, "---") || !pn.cell(cells[2]) {
			continue
		}
		rows = append(rows, workRow{Key: key, Section: section, What: strings.TrimSpace(cells[3]), State: strings.TrimSpace(cells[4]), Next: strings.TrimSpace(cells[5])})
	}
	if err := sc.Err(); err != nil {
		page.NotRead = append(page.NotRead, shortPath(path)+": "+err.Error())
	}
	rank := map[string]int{}
	for i, s := range workSections {
		rank[s] = i
	}
	sort.SliceStable(rows, func(i, j int) bool { return rank[rows[i].Section] < rank[rows[j].Section] })
	return rows, path
}

type dueRow struct {
	Key    string `json:"key"`
	Due    string `json:"due"`
	What   string `json:"what"`
	Status string `json:"status"`
}

func dueOpen(status string) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	for _, closed := range []string{"done", "dropped", "replaced", "closed", "cancel", "parked"} {
		if strings.HasPrefix(s, closed) {
			return false
		}
	}
	return true
}

func readDue(path string, pn pageNames, page *ProductPage) []dueRow {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	path = expandHome(path)
	var out []dueRow
	err := readJSONLines(path, func(line []byte) {
		var row dueRow
		if json.Unmarshal(line, &row) != nil || !dueOpen(row.Status) {
			return
		}
		if pn.mentions(row.Key) || pn.mentions(row.What) {
			out = append(out, row)
		}
	})
	if err != nil {
		page.NotRead = append(page.NotRead, shortPath(path)+": "+plainReadError(err))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Due < out[j].Due })
	return out
}

func pageOpenWork(rows []workRow, rowsFile string, dues []dueRow) ([]PageField, int) {
	const maxRows, maxDue = 4, 2
	out := []PageField{}
	date := fileDate(rowsFile)
	for i, r := range rows {
		if i >= maxRows {
			break
		}
		out = append(out, PageField{
			Value:  clipText(r.Key + ": " + r.What),
			Source: "work list, " + r.Section,
			Date:   date,
		})
	}
	for i, d := range dues {
		if i >= maxDue {
			break
		}
		out = append(out, PageField{
			Value:  clipText(d.Key + ": " + d.What),
			Source: "due list (" + firstWord(d.Status) + ")",
			Date:   dateOnly(d.Due),
		})
	}
	more := len(rows) + len(dues) - len(out)
	return out, more
}

func pageNextStep(rows []workRow, rowsFile string, dues []dueRow, app *GrowthApp) PageField {
	for _, r := range rows {
		if strings.TrimSpace(r.Next) != "" {
			return PageField{Value: clipText(r.Next), Source: "work list row " + r.Key, Date: fileDate(rowsFile)}
		}
	}
	if len(dues) > 0 {
		d := dues[0]
		return PageField{Value: clipText(d.What), Source: "due list row " + d.Key, Date: dateOnly(d.Due)}
	}
	if app != nil && len(app.NextMoves) > 0 {
		m := app.NextMoves[0]
		return PageField{Value: clipText(m.Title + ": " + m.Why), Source: "product growth next move", Date: dateOnly(app.Freshness.LatestDate)}
	}
	return PageField{Value: PageNoneYet}
}

func pageGrowthApp(homePath string, opts PageOptions, pn pageNames, window int) (*GrowthApp, error) {
	build := opts.growth
	if build == nil {
		build = BuildGrowth
	}
	g, err := build(homePath, GrowthOptions{Now: opts.Now, WindowDays: window})
	if err != nil {
		return nil, err
	}
	for i := range g.Apps {
		app := g.Apps[i]
		if pn.has(app.ProductID) {
			return &app, nil
		}
		for _, alias := range app.Aliases {
			if pn.has(alias) {
				return &app, nil
			}
		}
	}
	return nil, nil
}

type mainRow struct {
	Product, Main, MainRead, MainValue, Guard, GuardRead, GuardValue string
	Generic                                                          bool
}

var mainWindowRe = regexp.MustCompile(`window (\d+)`)
var mainDateRe = regexp.MustCompile(`\((\d{4}-\d{2}-\d{2})\)`)

func readMainNumbers(path string) ([]mainRow, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	var rows []mainRow
	inTable, date := false, ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "## ") {
			inTable = strings.Contains(strings.ToLower(line), "main number")
			if inTable {
				if m := mainDateRe.FindStringSubmatch(line); m != nil {
					date = m[1]
				}
			}
			continue
		}
		if !inTable || !strings.HasPrefix(line, "| ") {
			continue
		}
		c := strings.Split(line, "|")
		if len(c) < 9 {
			continue
		}
		product := strings.TrimSpace(c[1])
		if product == "Product" || strings.HasPrefix(product, "---") {
			continue
		}
		rows = append(rows, mainRow{
			Product: product, Main: strings.TrimSpace(c[2]), MainRead: strings.TrimSpace(c[3]), MainValue: strings.TrimSpace(c[4]),
			Guard: strings.TrimSpace(c[5]), GuardRead: strings.TrimSpace(c[6]), GuardValue: strings.TrimSpace(c[7]),
			Generic: strings.HasPrefix(strings.ToLower(product), "any other"),
		})
	}
	return rows, date, sc.Err()
}

func pageNumbers(homePath string, opts PageOptions, path string, pn pageNames, app *GrowthApp, growthErr error, page *ProductPage) []PageNumber {
	out := []PageNumber{}
	if growthErr != nil {
		page.NotRead = append(page.NotRead, "product growth: "+growthErr.Error())
	}
	if strings.TrimSpace(path) == "" {
		return out
	}
	path = expandHome(path)
	rows, tableDate, err := readMainNumbers(path)
	if err != nil {
		page.NotRead = append(page.NotRead, shortPath(path)+": "+plainReadError(err))
		return out
	}
	if tableDate == "" {
		tableDate = fileDate(path)
	}
	var row *mainRow
	for i := range rows {
		if !rows[i].Generic && pn.cell(rows[i].Product) {
			row = &rows[i]
			break
		}
	}
	if row == nil && app != nil && app.Kind == "ios_app" {
		for i := range rows {
			if rows[i].Generic {
				row = &rows[i]
				break
			}
		}
	}
	if row == nil {
		return out
	}
	tableSource := shortPath(path) + " main-number table"
	table := func(value string) PageField {
		if row.Generic || strings.TrimSpace(value) == "" {
			return PageField{Value: PageNoneYet}
		}
		return PageField{Value: clipText(value), Source: tableSource, Date: tableDate}
	}

	main := PageNumber{Role: "main", What: row.Main, Table: table(row.MainValue), Latest: PageField{Value: PageNoneYet}}
	if strings.HasPrefix(row.MainRead, "A") && countsPurchases(row.Main) {
		window := 28
		if m := mainWindowRe.FindStringSubmatch(row.MainRead); m != nil {
			window, _ = strconv.Atoi(m[1])
		}
		latest := app
		if window != 28 {
			latest = nil
			if w, err := pageGrowthApp(homePath, opts, pn, window); err == nil {
				latest = w
			}
		}
		if latest != nil {
			if k, ok := latest.Kpis["iap_units"]; ok && k.HasData && k.Value != nil {
				main.Latest = PageField{
					Value:  fmt.Sprintf("%s (%s..%s)", trimFloat(*k.Value), k.WindowStart, k.WindowEnd),
					Source: "Apple sales via `compound product growth`",
					Date:   k.LatestDate,
				}
			}
		}
	}
	out = append(out, main)

	guard := PageNumber{Role: "guard", What: row.Guard, Table: table(row.GuardValue), Latest: PageField{Value: PageNoneYet}}
	if strings.HasPrefix(row.GuardRead, "A") && strings.Contains(strings.ToLower(row.Guard), "rating") && app != nil && app.FunnelLens != nil {
		if r := app.FunnelLens.Ratings; r != nil && r.Count > 0 && r.Average != nil {
			guard.Latest = PageField{
				Value:  fmt.Sprintf("%s from %d ratings", trimFloat(*r.Average), r.Count),
				Source: "Apple ratings via `compound product growth`",
				Date:   r.Date,
			}
		}
	}
	out = append(out, guard)
	return out
}

func countsPurchases(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "purchase") || strings.Contains(l, "sale")
}

type tryRow struct {
	Kind   string `json:"kind"`
	TryID  string `json:"try_id"`
	At     string `json:"at"`
	What   string `json:"what"`
	Growth *struct {
		Product string   `json:"product"`
		Channel string   `json:"channel"`
		ReadOn  []string `json:"read_on"`
	} `json:"growth"`
}

func readTries(path string, pn pageNames, page *ProductPage) ([]PageField, []PageField) {
	tries, shipped := []PageField{}, []PageField{}
	if strings.TrimSpace(path) == "" {
		return tries, shipped
	}
	path = expandHome(path)
	var starts, ships []tryRow
	ended := map[string]bool{}
	err := readJSONLines(path, func(line []byte) {
		var row tryRow
		if json.Unmarshal(line, &row) != nil {
			return
		}
		switch row.Kind {
		case "end":
			ended[row.TryID] = true
		case "start":
			if row.Growth != nil && pn.has(row.Growth.Product) {
				starts = append(starts, row)
			}
		case "shipped":
			if row.Growth != nil && pn.has(row.Growth.Product) {
				ships = append(ships, row)
			}
		}
	})
	if err != nil {
		page.NotRead = append(page.NotRead, shortPath(path)+": "+plainReadError(err))
		return tries, shipped
	}
	newestFirst := func(rows []tryRow) {
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].At > rows[j].At })
	}
	newestFirst(starts)
	newestFirst(ships)
	for _, s := range starts {
		if ended[s.TryID] || len(tries) >= 4 {
			continue
		}
		reads := "no read date set"
		if len(s.Growth.ReadOn) > 0 {
			reads = "read " + strings.Join(s.Growth.ReadOn, ", ")
		}
		text := s.What
		if s.Growth.Channel != "" {
			text = s.Growth.Channel + ": " + text
		}
		tries = append(tries, PageField{Value: clipText(reads + " | " + text), Source: "trial log " + s.TryID, Date: dateOnly(s.At)})
	}
	for _, s := range ships {
		if len(shipped) >= 3 {
			break
		}
		shipped = append(shipped, PageField{Value: clipText(s.What), Source: "trial log " + s.TryID, Date: dateOnly(s.At)})
	}
	return tries, shipped
}

func pageLearned(cfg PageConfig, facts map[string]map[string]mem.Claim, pn pageNames, page *ProductPage) []PageField {
	out := []PageField{}
	var learned []LearnedFact
	var sources []string
	for entity, byPred := range facts {
		for pred, c := range byPred {
			if !strings.HasPrefix(pred, "learned.") {
				continue
			}
			var fact LearnedFact
			if json.Unmarshal([]byte(c.Object), &fact) != nil || strings.TrimSpace(fact.Fact) == "" {
				continue
			}
			learned = append(learned, fact)
			sources = append(sources, entity+" "+pred)
		}
	}
	idx := make([]int, len(learned))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return learned[idx[a]].At.After(learned[idx[b]].At) })
	for n, i := range idx {
		if n >= 2 {
			break
		}
		out = append(out, PageField{Value: clipText(learned[i].Fact), Source: "product ledger, " + sources[i], Date: learned[i].At.UTC().Format("2006-01-02")})
	}
	for _, folder := range []struct{ dir, label string }{{cfg.Customers, "customers page"}, {cfg.Dossiers, "dossier"}} {
		if strings.TrimSpace(folder.dir) == "" {
			continue
		}
		dir := expandHome(folder.dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			page.NotRead = append(page.NotRead, shortPath(dir)+": "+plainReadError(err))
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || filepath.Ext(name) != ".md" || !pn.has(strings.TrimSuffix(name, ".md")) {
				continue
			}
			path := filepath.Join(dir, name)
			out = append(out, PageField{Value: clipText(folder.label + ": " + firstHeading(path)), Source: shortPath(path), Date: fileDate(path)})
		}
	}
	if strings.TrimSpace(cfg.MemoryTree) != "" {
		path := expandHome(cfg.MemoryTree)
		notes, err := readMemoryTopic(path, pn)
		if err != nil {
			page.NotRead = append(page.NotRead, shortPath(path)+": "+plainReadError(err))
		}
		for i, n := range notes {
			if i >= 3 {
				break
			}
			out = append(out, n)
		}
	}
	return out
}

var memoryItemRe = regexp.MustCompile(`^- \[([^\]]+)\]\(([^)]+)\) — (\d{4}-\d{2}-\d{2}) · (.*)$`)
var memoryTopicRe = regexp.MustCompile(`^## (.+?) \(\d+\)\s*$`)

func readMemoryTopic(path string, pn pageNames) ([]PageField, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []PageField
	topic := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		if m := memoryTopicRe.FindStringSubmatch(line); m != nil {
			topic = ""
			if pn.has(m[1]) {
				topic = m[1]
			}
			continue
		}
		if topic == "" {
			continue
		}
		if m := memoryItemRe.FindStringSubmatch(line); m != nil {
			out = append(out, PageField{Value: clipText("note: " + m[4]), Source: "memory note " + strings.TrimSuffix(filepath.Base(m[2]), ".md"), Date: m[3]})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out, sc.Err()
}

func pageRelease(homePath string, opts PageOptions, members []string, productID string, page *ProductPage) PageField {
	read := opts.release
	if read == nil {
		read = sourceobs.LoadReleaseObservationsReport
	}
	ids := uniqueSorted(append(append([]string{}, members...), productID))
	report, err := read(homePath, ids, opts.Now)
	date := opts.Now.UTC().Format("2006-01-02")
	if err != nil {
		return PageField{Value: "invalid: " + clipText(err.Error()), Source: "release observations", Date: date}
	}
	for _, skipped := range report.Skipped {
		page.NotRead = append(page.NotRead, "release read skipped "+plainCorruption(skipped))
	}
	order := append([]string{productID}, ids...)
	var got ReleaseAwareness
	for _, id := range order {
		got = buildReleaseAwareness(id, ReleaseIdentity{}, ReleaseAwarenessOptions{Now: opts.Now}, report)
		if got.Status != "unobserved" {
			break
		}
	}
	if got.Status == "unobserved" {
		return PageField{Value: PageNoneYet + " (no release observation recorded)", Source: "release observations", Date: date}
	}
	if observed := dateOnly(got.LatestObservedAt); observed != "" {
		date = observed
	}
	return PageField{Value: got.Status, Source: "release observations for " + got.ProductID, Date: date}
}

func RenderProductPage(w io.Writer, p ProductPage) {
	if p.Status != "ok" {
		fmt.Fprintf(w, "# product page %s\n\n- status: %s\n- next: %s\n", p.Query, p.Status, p.Next)
		return
	}
	title := p.Name
	if title == "" {
		title = p.ProductID
	}
	fmt.Fprintf(w, "# %s  (%s)\n", title, p.ProductID)
	if others := otherNames(p); others != "" {
		fmt.Fprintf(w, "Also called: %s\n", others)
	}
	field := func(label string, f PageField) {
		fmt.Fprintf(w, "%-8s %s%s\n", label+":", f.Value, sourceSuffix(f))
	}
	field("Owner", p.Owner)
	field("Stage", p.Stage)
	field("Next", p.NextStep)
	fmt.Fprintln(w, "\nNumbers it is steered by:")
	if len(p.Numbers) == 0 {
		fmt.Fprintf(w, "  %s (no row in the main-number table)\n", PageNoneYet)
	}
	for _, n := range p.Numbers {
		fmt.Fprintf(w, "  %s: %s\n", n.Role, clipText(n.What))
		fmt.Fprintf(w, "    when chosen: %s%s\n", n.Table.Value, sourceSuffix(n.Table))
		fmt.Fprintf(w, "    latest: %s%s\n", n.Latest.Value, sourceSuffix(n.Latest))
	}
	list := func(heading string, items []PageField, more int) {
		fmt.Fprintf(w, "\n%s:\n", heading)
		if len(items) == 0 {
			fmt.Fprintf(w, "  %s\n", PageNoneYet)
		}
		for _, it := range items {
			fmt.Fprintf(w, "  - %s%s\n", it.Value, sourceSuffix(it))
		}
		if more > 0 {
			fmt.Fprintf(w, "  (%d more)\n", more)
		}
	}
	list("Open work", p.OpenWork, p.OpenWorkMore)
	list("Growth tries in flight", p.Tries, 0)
	list("Last shipped changes", p.Shipped, 0)
	list("What was learned", p.Learned, 0)
	fmt.Fprintln(w)
	field("Release", p.Release)
	if len(p.NotRead) > 0 {
		fmt.Fprintln(w, "\nNot read:")
		for _, n := range p.NotRead {
			fmt.Fprintf(w, "  - %s\n", clipText(n))
		}
	}
}

func RunPageCLI(args []string, homePath string, store *mem.Store, stdout, stderr io.Writer) int {
	var query []string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case strings.HasPrefix(a, "--"):
			fmt.Fprintln(stderr, PageUsage())
			return 2
		default:
			query = append(query, a)
		}
	}
	if len(query) == 0 {
		fmt.Fprintln(stderr, PageUsage())
		return 2
	}
	page, err := BuildProductPage(homePath, store, strings.Join(query, " "), PageOptions{})
	if err != nil {
		fmt.Fprintln(stderr, "product page:", err)
		return 1
	}
	if asJSON {
		blob, err := json.MarshalIndent(page, "", "  ")
		if err != nil {
			fmt.Fprintln(stderr, "product page:", err)
			return 1
		}
		fmt.Fprintln(stdout, string(blob))
	} else {
		RenderProductPage(stdout, page)
	}
	if page.Status != "ok" {
		return 1
	}
	return 0
}

func PageUsage() string {
	return "usage: compound product page <product> [--json]   (any name the product goes by)"
}

func sourceSuffix(f PageField) string {
	if f.Source == "" && f.Date == "" {
		return ""
	}
	if f.Date == "" {
		return "  [" + f.Source + "]"
	}
	if f.Source == "" {
		return "  [" + f.Date + "]"
	}
	return "  [" + f.Source + ", " + f.Date + "]"
}

func otherNames(p ProductPage) string {
	seen := map[string]bool{identityKey(p.Name): true}
	var out []string
	for _, n := range p.Names {
		k := identityKey(n)
		if k == "" || seen[k] || strings.Contains(n, "/") || strings.Contains(n, ":") && !strings.HasPrefix(n, "product:") {
			continue
		}
		seen[k] = true
		out = append(out, strings.TrimPrefix(n, "product:"))
	}
	return strings.Join(out, ", ")
}

func readJSONLines(path string, fn func([]byte)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<16), 1<<24)
	for sc.Scan() {
		if line := sc.Bytes(); len(strings.TrimSpace(string(line))) > 0 {
			fn(line)
		}
	}
	return sc.Err()
}

func firstHeading(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return filepath.Base(path)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for i := 0; sc.Scan() && i < 20; i++ {
		if line := strings.TrimSpace(sc.Text()); strings.HasPrefix(line, "#") {
			return strings.TrimSpace(strings.TrimLeft(line, "#"))
		}
	}
	return filepath.Base(path)
}

func fileDate(path string) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return info.ModTime().Format("2006-01-02")
}

func dateOnly(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 10 {
		return value[:10]
	}
	return value
}

func clipText(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if r := []rune(value); len(r) > pageMaxText {
		return string(r[:pageMaxText-1]) + "…"
	}
	return value
}

func firstWord(value string) string {
	if f := strings.Fields(value); len(f) > 0 {
		return strings.TrimRight(f[0], ":,;")
	}
	return "open"
}

func trimFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func firstNonEmptyPage(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func uniqueSorted(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func expandHome(path string) string {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, path[2:])
		}
	}
	return path
}

func shortPath(path string) string {
	if h, err := os.UserHomeDir(); err == nil && h != "" && strings.HasPrefix(path, h+string(filepath.Separator)) {
		return "~" + path[len(h):]
	}
	return path
}

func plainReadError(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "file missing"
	case errors.Is(err, fs.ErrPermission):
		return "no permission to read"
	}
	return err.Error()
}

var corruptionWords = map[string]string{
	"blank_id":         "empty id",
	"id_mismatch":      "id differs from file name",
	"symlink":          "a link, not a file",
	"invalid_filename": "not a candidate file name",
	"missing_record":   "no record inside",
}

func plainCorruption(warning string) string {
	entry, code, ok := strings.Cut(warning, " corrupt: ")
	if !ok {
		return warning
	}
	if words, known := corruptionWords[strings.TrimSpace(code)]; known {
		return entry + ": " + words
	}
	return entry + ": " + code
}
