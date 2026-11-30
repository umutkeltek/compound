package product

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type pdlaw2AdObs struct {
	campaign, name, date, currency string
	spend, impressions, clicks     float64
	conversions                    float64
	revenue                        string
}

type pdlaw2AdImport struct {
	product, account, override string
	rows                       []pdlaw2AdObs
}

type pdlaw2AdFolded struct {
	name                                             string
	spend, impressions, clicks, conversions, revenue float64
	hasRevenue                                       bool
	contributions, revenueContributions              int
}

func (imp pdlaw2AdImport) csv() []byte {
	var b strings.Builder
	b.WriteString("date,campaign_id,campaign_name,spend,impressions,clicks,conversions,revenue,currency\n")
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, r := range imp.rows {
		b.WriteString(strings.Join([]string{r.date, r.campaign, r.name, num(r.spend), num(r.impressions), num(r.clicks), num(r.conversions), r.revenue, r.currency}, ",") + "\n")
	}
	return []byte(b.String())
}

func (imp pdlaw2AdImport) fold() (map[string]pdlaw2AdFolded, []string) {
	out := map[string]pdlaw2AdFolded{}
	var order []string
	for _, r := range imp.rows {
		currency := strings.ToUpper(strings.TrimSpace(r.currency))
		if currency == "" {
			currency = strings.ToUpper(strings.TrimSpace(imp.override))
		}
		key := strings.Join([]string{"other", imp.product, imp.account, r.campaign, r.date, currency}, "|")
		f, seen := out[key]
		if !seen {
			f.name = r.name
			order = append(order, key)
		}
		f.spend += r.spend
		f.impressions += r.impressions
		f.clicks += r.clicks
		f.conversions += r.conversions
		f.contributions++
		if r.revenue != "" {
			v, err := strconv.ParseFloat(r.revenue, 64)
			if err != nil {
				panic(err)
			}
			f.revenue += v
			f.hasRevenue = true
			f.revenueContributions++
		}
		out[key] = f
	}
	return out, order
}

func pdlaw2AdKey(r AdRow) string {
	return strings.Join([]string{r.Platform, r.ProductID, r.Account, r.CampaignID, r.Date, r.Currency}, "|")
}

func pdlaw2FoldedOf(r AdRow) pdlaw2AdFolded {
	total, withRevenue := r.Contributions, r.RevenueContributions
	if total <= 0 {
		total, withRevenue = 1, 0
		if r.HasRevenue {
			withRevenue = 1
		}
	}
	return pdlaw2AdFolded{name: r.CampaignName, spend: r.Spend, impressions: r.Impressions, clicks: r.Clicks, conversions: r.Conversions, revenue: r.Revenue, hasRevenue: r.HasRevenue, contributions: total, revenueContributions: withRevenue}
}

func pdlaw2AdImportOf(c *pdlawCase) pdlaw2AdImport {
	imp := pdlaw2AdImport{product: c.pick("product:alpha", "product:beta"), account: c.pick("", "acct-a"), override: c.pick("", "", " usd", "EUR")}
	imp.rows = make([]pdlaw2AdObs, 1+c.intN(5))
	for i := range imp.rows {
		imp.rows[i] = pdlaw2AdObs{
			campaign:    c.pick("camp-1", "camp-2"),
			name:        c.pick("Spring", "Summer"),
			date:        pdlawDay(c.intN(3)),
			currency:    c.pick("", "", "USD", "usd", "EUR", "JPY"),
			spend:       c.pickFloat(0, 1.5, 7.5, 12, 100.25),
			impressions: c.pickFloat(0, 10, 2500),
			clicks:      c.pickFloat(0, 1, 40),
			conversions: c.pickFloat(0, 2),
			revenue:     c.pick("", "", "0", "1.5", "7.5"),
		}
	}
	return imp
}

func pdlaw2LegacyRows(c *pdlawCase) []AdRow {
	var rows []AdRow
	for i := c.intN(3); i > 0; i-- {
		r := AdRow{
			SchemaVersion: AdsRowSchemaVersion,
			ID:            "adrow_legacy_" + strconv.Itoa(i),
			Platform:      "other",
			ProductID:     c.pick("product:alpha", "product:beta"),
			Account:       c.pick("", "acct-a"),
			CampaignID:    c.pick("camp-1", "camp-2"),
			CampaignName:  c.pick("Spring", "Summer"),
			Date:          pdlawDay(c.intN(3)),
			Currency:      c.pick("", "USD", "EUR"),
			Spend:         c.pickFloat(1.5, 12),
			Impressions:   c.pickFloat(10, 2500),
			Clicks:        c.pickFloat(0, 1),
			Conversions:   c.pickFloat(0, 2),
		}
		if c.coin() {
			r.Revenue, r.HasRevenue = 7.5, true
		}
		rows = append(rows, r)
	}
	return rows
}

func pdlaw2LegacyImport(r AdRow) pdlaw2AdImport {
	revenue := ""
	if r.HasRevenue {
		revenue = strconv.FormatFloat(r.Revenue, 'f', -1, 64)
	}
	return pdlaw2AdImport{product: r.ProductID, account: r.Account, rows: []pdlaw2AdObs{{campaign: r.CampaignID, name: r.CampaignName, date: r.Date, currency: r.Currency, spend: r.Spend, impressions: r.Impressions, clicks: r.Clicks, conversions: r.Conversions, revenue: revenue}}}
}

func pdlaw2ReadLedger(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func pdlaw2RunAdsHistory(c *pdlawCase, steps int, script []pdlaw2AdImport) {
	t := c.t
	home := t.TempDir()
	ledger := adsRowsLog(home)
	model := map[string]pdlaw2AdFolded{}
	var history []string
	var done []pdlaw2AdImport
	if legacy := pdlaw2LegacyRows(c); len(legacy) > 0 && script == nil {
		var b strings.Builder
		for _, r := range legacy {
			line, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(append(line, '\n'))
			model[pdlaw2AdKey(r)] = pdlaw2FoldedOf(r)
			done = append(done, pdlaw2LegacyImport(r))
		}
		pdlawWrite(t, ledger, []byte(b.String()))
		history = append(history, "legacy ledger "+pdlawJSON(t, legacy))
	}
	report := filepath.Join(t.TempDir(), "report.csv")
	for step := 0; step < steps; step++ {
		imp := pdlaw2AdImportOf(c)
		switch {
		case step < len(script):
			imp = script[step]
		case len(done) > 0 && c.intN(3) == 0:
			imp = done[c.intN(len(done))]
		}
		history = append(history, "import "+pdlawJSON(t, map[string]any{"product": imp.product, "account": imp.account, "currency": imp.override, "csv": string(imp.csv())}))
		pdlawWrite(t, report, imp.csv())
		before := pdlaw2ReadLedger(t, ledger)
		got, err := ImportAdsReport(home, report, AdsImportOptions{Platform: "other", ProductID: imp.product, Account: imp.account, Currency: imp.override, Now: tProduct.Add(time.Duration(step) * time.Minute)})
		if err != nil {
			c.fatalf("after %s: the import failed: %v", strings.Join(history, " -> "), err)
		}
		done = append(done, imp)
		folded, order := imp.fold()
		fresh, updated, unchanged := 0, 0, 0
		for _, key := range order {
			prev, seen := model[key]
			switch {
			case !seen:
				fresh++
			case prev == folded[key]:
				unchanged++
			default:
				updated++
			}
			model[key] = folded[key]
		}
		after := pdlaw2ReadLedger(t, ledger)
		if !strings.HasPrefix(string(after), string(before)) {
			c.fatalf("after %s: the ledger was rewritten, not appended to (%d bytes before, %d after)", strings.Join(history, " -> "), len(before), len(after))
		}
		if appended := strings.Count(string(after[len(before):]), "\n"); appended != fresh+updated {
			c.fatalf("after %s: the ledger appended %d rows; want one per new or changed identity (%d)", strings.Join(history, " -> "), appended, fresh+updated)
		}
		if got.Import.RowsNew != fresh || got.Import.RowsUpdated != updated || got.Import.RowsUnchanged != unchanged {
			c.fatalf("after %s: the receipt reads new=%d updated=%d unchanged=%d; want %d %d %d", strings.Join(history, " -> "), got.Import.RowsNew, got.Import.RowsUpdated, got.Import.RowsUnchanged, fresh, updated, unchanged)
		}
		rows, err := LoadAdRows(home)
		if err != nil {
			t.Fatal(err)
		}
		latest := LatestAdRows(rows)
		live := map[string]pdlaw2AdFolded{}
		for _, r := range latest {
			if _, dup := live[pdlaw2AdKey(r)]; dup {
				c.fatalf("after %s: the folded ledger holds observation %s twice", strings.Join(history, " -> "), pdlaw2AdKey(r))
			}
			live[pdlaw2AdKey(r)] = pdlaw2FoldedOf(r)
		}
		if len(live) != len(model) {
			c.fatalf("after %s: the folded ledger holds %d observations; want %d: %s", strings.Join(history, " -> "), len(live), len(model), pdlawJSON(t, latest))
		}
		for key, want := range model {
			if have, ok := live[key]; !ok || have != want {
				c.fatalf("after %s: observation %s folds to %+v (present=%t); want %+v: the newest import of an identity replaces it whole", strings.Join(history, " -> "), key, have, ok, want)
			}
		}
	}
}

func TestLaw_AdsLedger_ImportFoldsByIdentityAndOnlyGrows(t *testing.T) {
	c := pdlawStart(t)
	row := func(spend float64, revenue, currency string) pdlaw2AdObs {
		return pdlaw2AdObs{campaign: "camp-1", name: "Spring", date: pdlawDay(0), currency: currency, spend: spend, impressions: 10, revenue: revenue}
	}
	one := func(rows ...pdlaw2AdObs) pdlaw2AdImport {
		return pdlaw2AdImport{product: "product:alpha", rows: rows}
	}
	pdlaw2RunAdsHistory(c, 6, []pdlaw2AdImport{one(row(1.5, "0", "USD")), one(row(0, "1.5", "USD")), one(row(0, "1.5", "USD")), one(row(0, "7.5", "USD")), one(row(0, "", "USD")), one(row(1.5, "0", "USD"))})
	pdlaw2RunAdsHistory(c, 4, []pdlaw2AdImport{one(row(12, "", "")), one(row(12, "", "USD")), one(row(12, "", ""), pdlaw2AdObs{campaign: "camp-1", name: "Spring", date: pdlawDay(0)}), one(row(12, "", ""))})
	renamed := row(12, "", "USD")
	renamed.name = "Summer"
	pdlaw2RunAdsHistory(c, 3, []pdlaw2AdImport{one(row(12, "", "USD")), one(renamed), one(renamed)})
	for i := 0; i < c.iterations(25); i++ {
		pdlaw2RunAdsHistory(c, 6, nil)
	}
}
