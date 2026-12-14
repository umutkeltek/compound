package product

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var growthASCSalesSeriesRel = filepath.Join("private", "metrics", "raw", "asc-sales-backfill", "daily-app-series.jsonl")

var growthASCSalesDaysIndexRel = filepath.Join("private", "metrics", "raw", "asc-sales-backfill", "daily-days-index.jsonl")

var growthASCAppRefRE = regexp.MustCompile(`^asc:app:(\d+)$`)

type growthSalesRow struct {
	FetchedOn            string             `json:"fetched_on"`
	Date                 string             `json:"date"`
	AppleIdentifier      string             `json:"apple_identifier"`
	DeveloperProceedsUSD *float64           `json:"developer_proceeds_usd"`
	Units                *float64           `json:"units"`
	AppUnits             *float64           `json:"app_units"`
	IAPUnits             *float64           `json:"iap_units"`
	FirstDownloads       *float64           `json:"first_downloads"`
	Redownloads          *float64           `json:"redownloads"`
	Updates              *float64           `json:"updates"`
	RefundUnits          *float64           `json:"refund_units"`
	TrialStarts          *float64           `json:"subscription_trial_starts"`
	PaidStarts           *float64           `json:"subscription_paid_starts"`
	Renewals             *float64           `json:"subscription_renewals"`
	Final                *bool              `json:"final"`
	ProductTypes         map[string]float64 `json:"product_types"`
	PaidUnits            *float64           `json:"paid_units"`
	BuyersNet            *float64           `json:"buyers_net"`
	Versions             map[string]float64 `json:"versions"`
	USPrices             map[string]float64 `json:"us_prices"`
	CountryDownloads     map[string]float64 `json:"country_first_downloads"`
	CountryPaid          map[string]float64 `json:"country_paid"`
	CountryBuyersNet     map[string]float64 `json:"country_buyers_net"`
	CountryProceedsUSD   map[string]float64 `json:"country_proceeds_usd"`

	BuyersNetBySKU        map[string]float64            `json:"buyers_net_by_sku"`
	CountryBuyersNetBySKU map[string]map[string]float64 `json:"country_buyers_net_by_sku"`

	MainProduct          string             `json:"-"`
	MainBuyersNet        *float64           `json:"-"`
	OtherBuyersNet       *float64           `json:"-"`
	CountryMainBuyersNet map[string]float64 `json:"-"`
}

func (r growthSalesRow) buyerCountries() map[string]float64 {
	if r.MainProduct != "" {
		return r.CountryMainBuyersNet
	}
	return r.CountryBuyersNet
}

func (r growthSalesRow) mainPaidUnits() *float64 {
	if r.MainProduct == "" || r.PaidUnits == nil {
		return r.PaidUnits
	}
	v := *r.PaidUnits
	for sku, n := range r.BuyersNetBySKU {
		if sku != r.MainProduct && n > 0 {
			v -= n
		}
	}
	return growthPtr(v)
}

func growthSalesMainProducts(rows []growthSalesRow) {
	totals := map[string]map[string]float64{}
	for _, r := range rows {
		for sku, v := range r.BuyersNetBySKU {
			if totals[r.AppleIdentifier] == nil {
				totals[r.AppleIdentifier] = map[string]float64{}
			}
			totals[r.AppleIdentifier][sku] += v
		}
	}
	main := map[string]string{}
	for app, by := range totals {
		best := ""
		for _, sku := range growthSortedKeys(by) {
			if by[sku] > 0 && (best == "" || by[sku] > by[best]) {
				best = sku
			}
		}
		main[app] = best
	}
	for i := range rows {
		r := &rows[i]
		sku := main[r.AppleIdentifier]
		if sku == "" || r.BuyersNetBySKU == nil || r.BuyersNet == nil {
			continue
		}
		r.MainProduct = sku
		r.MainBuyersNet = growthPtr(r.BuyersNetBySKU[sku])
		r.OtherBuyersNet = growthPtr(*r.BuyersNet - r.BuyersNetBySKU[sku])
		if r.CountryBuyersNetBySKU != nil {
			r.CountryMainBuyersNet = map[string]float64{}
			for code, v := range r.CountryBuyersNetBySKU[sku] {
				r.CountryMainBuyersNet[code] = v
			}
		}
	}
}

type ascSalesDayIndexRow struct {
	Date       string `json:"date"`
	Status     string `json:"status"`
	FetchedOn  string `json:"fetched_on"`
	Final      *bool  `json:"final"`
	RawRows    *int   `json:"raw_rows"`
	SeriesRows *int   `json:"series_rows"`
}

func growthASCSalesValues(r growthSalesRow) []struct {
	metric string
	v      *float64
} {
	return []struct {
		metric string
		v      *float64
	}{
		{"app_store_connect_developer_proceeds_usd", r.DeveloperProceedsUSD},
		{"app_store_connect_units", r.Units},
		{"app_store_connect_app_units", r.AppUnits},
		{"app_store_connect_iap_units", r.IAPUnits},
		{growthSalesFirstDownloads, r.FirstDownloads},
		{"app_store_connect_redownloads", r.Redownloads},
		{"app_store_connect_updates", r.Updates},
		{growthRefundsMetric, r.RefundUnits},
		{growthBuyersNetMetric, r.BuyersNet},
		{growthMainBuyersMetric, r.MainBuyersNet},
		{growthOtherBuyersMetric, r.OtherBuyersNet},
		{growthSalesTrialStarts, r.TrialStarts},
		{growthSalesPaidStarts, r.PaidStarts},
		{growthSalesRenewals, r.Renewals},
	}
}

const growthBuyersNetMetric = "app_store_connect_buyers_net"

const (
	growthMainBuyersMetric  = "app_store_connect_main_product_buyers_net"
	growthOtherBuyersMetric = "app_store_connect_other_products_buyers_net"
)

const growthRefundsMetric = "app_store_connect_refund_units"

const (
	growthSalesTrialStarts = "app_store_connect_sales_trial_starts"
	growthSalesPaidStarts  = "app_store_connect_sales_paid_starts"
	growthSalesRenewals    = "app_store_connect_sales_renewals"
)

func growthSoldKind(productType string) string {
	switch productType {
	case "IAY":
		return GrowthModelSubscription
	case "IA1", "IA9", "IAC":
		return GrowthModelOneTime
	}
	return ""
}

const growthSalesFirstDownloads = "app_store_connect_first_downloads"

func loadGrowthASCSalesSeries(homePath string) ([]growthSalesRow, error) {
	var out []growthSalesRow
	err := readJSONL(filepath.Join(homePath, growthASCSalesSeriesRel), func(line []byte) error {
		var r growthSalesRow
		if json.Unmarshal(line, &r) != nil {
			return nil
		}
		if r.BuyersNet == nil && r.PaidUnits != nil && r.RefundUnits != nil {
			r.BuyersNet = growthPtr(*r.PaidUnits - *r.RefundUnits)
		}
		if r.CountryBuyersNet == nil && r.RefundUnits != nil && *r.RefundUnits == 0 {
			r.CountryBuyersNet = r.CountryPaid
		}
		r.AppleIdentifier = strings.TrimSpace(r.AppleIdentifier)
		r.Date = strings.TrimSpace(r.Date)
		if r.AppleIdentifier == "" || r.Date == "" {
			return nil
		}
		if _, ok := parseGrowthDay(r.Date); !ok {
			return nil
		}
		out = append(out, r)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	growthSalesMainProducts(out)
	return out, err
}

func loadASCSalesDaysIndex(homePath string) ([]ascSalesDayIndexRow, error) {
	var out []ascSalesDayIndexRow
	err := readJSONL(filepath.Join(homePath, growthASCSalesDaysIndexRel), func(line []byte) error {
		var r ascSalesDayIndexRow
		if json.Unmarshal(line, &r) != nil {
			return nil
		}
		r.Date = strings.TrimSpace(r.Date)
		if _, ok := parseGrowthDay(r.Date); !ok {
			return nil
		}
		out = append(out, r)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return out, err
}

const growthStoreFinalLookback = 4

func growthStoreWindowEnd(rows []growthSalesRow, index []ascSalesDayIndexRow, asOf time.Time) int {
	asOfStr := growthDayStr(asOf)
	newest := ""
	for _, r := range rows {
		if r.Final != nil && *r.Final && r.Date <= asOfStr && r.Date > newest {
			newest = r.Date
		}
	}
	for _, d := range index {
		if d.Final != nil && *d.Final && d.Date <= asOfStr && d.Date > newest {
			newest = d.Date
		}
	}
	t, ok := parseGrowthDay(newest)
	if !ok {
		return 0
	}
	age := int(asOf.Sub(t).Hours() / 24)
	if age < 0 || age > growthStoreFinalLookback {
		return 0
	}
	return age
}

var growthSalesDayExists = map[string]bool{"reported": true, "no_sales": true}

func growthSalesSoleApps(ids map[string]map[*growthGroup]bool) []*growthGroup {
	shared := map[*growthGroup]bool{}
	for _, groups := range ids {
		if len(groups) > 1 {
			for g := range groups {
				shared[g] = true
			}
		}
	}
	seen := map[*growthGroup]bool{}
	var out []*growthGroup
	for _, appID := range growthSortedKeys(ids) {
		if len(ids[appID]) != 1 {
			continue
		}
		for g := range ids[appID] {
			if !shared[g] && !seen[g] {
				seen[g] = true
				out = append(out, g)
			}
		}
	}
	return out
}

func growthSalesDayComplete(d ascSalesDayIndexRow, seriesRows int) bool {
	switch d.Status {
	case "reported":
		return d.SeriesRows != nil && *d.SeriesRows == seriesRows
	case "no_sales":
		return seriesRows == 0 && (d.SeriesRows == nil || *d.SeriesRows == 0)
	}
	return false
}

func applyGrowthASCSalesZeroDays(rows []growthSalesRow, index []ascSalesDayIndexRow, ids map[string]map[*growthGroup]bool, asOf string) {
	if len(index) == 0 || len(rows) == 0 {
		return
	}
	perDay := map[string]int{}
	carried := map[string]map[string]bool{}
	firstCarried := map[string]string{}
	firstRow := map[string]string{}
	for _, r := range rows {
		perDay[r.Date]++
		if first, ok := firstRow[r.AppleIdentifier]; !ok || r.Date < first {
			firstRow[r.AppleIdentifier] = r.Date
		}
		for _, mv := range growthASCSalesValues(r) {
			if mv.v == nil {
				continue
			}
			if carried[r.Date] == nil {
				carried[r.Date] = map[string]bool{}
			}
			carried[r.Date][mv.metric] = true
			if first, ok := firstCarried[mv.metric]; !ok || r.Date < first {
				firstCarried[mv.metric] = r.Date
			}
		}
	}
	newestReport := ""
	for _, d := range index {
		if growthSalesDayExists[d.Status] && d.Date <= asOf && d.Date > newestReport {
			newestReport = d.Date
		}
	}
	metrics := growthASCSalesValues(growthSalesRow{})
	for _, g := range growthSalesSoleApps(ids) {
		first := ""
		for appID, groups := range ids {
			if day, ok := firstRow[appID]; ok && groups[g] && (first == "" || day < first) {
				first = day
			}
		}
		onFile := map[string]bool{}
		for _, mv := range metrics {
			for d, pv := range g.signals[mv.metric] {
				onFile[d] = true
				if pv.v > 0 && (first == "" || d < first) {
					first = d
				}
			}
		}
		if first == "" {
			g.salesUnlisted = newestReport
			continue
		}
		for _, d := range index {
			if !growthSalesDayExists[d.Status] || d.Date > asOf || d.Date < first || onFile[d.Date] {
				continue
			}
			if !growthSalesDayComplete(d, perDay[d.Date]) {
				continue
			}
			for _, mv := range metrics {
				known := carried[d.Date][mv.metric]
				if perDay[d.Date] == 0 {
					firstDay, ok := firstCarried[mv.metric]
					known = ok && firstDay <= d.Date
				}
				if !known {
					continue
				}
				byDate := g.signals[mv.metric]
				if byDate == nil {
					byDate = map[string]growthPV{}
					g.signals[mv.metric] = byDate
				}
				byDate[d.Date] = growthPV{}
			}
		}
	}
}

func applyGrowthASCSales(rows []growthSalesRow, ids map[string]map[*growthGroup]bool, asOf string) {
	for _, r := range rows {
		if r.Date > asOf || len(ids[r.AppleIdentifier]) != 1 {
			continue
		}
		var g *growthGroup
		for only := range ids[r.AppleIdentifier] {
			g = only
		}
		if r.MainProduct != "" {
			if g.mainProducts == nil {
				g.mainProducts = map[string]bool{}
			}
			g.mainProducts[r.MainProduct] = true
		}
		for productType, units := range r.ProductTypes {
			if kind := growthSoldKind(productType); kind != "" && units > 0 {
				if g.soldKinds == nil {
					g.soldKinds = map[string]bool{}
				}
				g.soldKinds[kind] = true
			}
		}
		for _, mv := range growthASCSalesValues(r) {
			if mv.v == nil {
				continue
			}
			byDate := g.signals[mv.metric]
			if byDate == nil {
				byDate = map[string]growthPV{}
				g.signals[mv.metric] = byDate
			}
			byDate[r.Date] = growthPV{v: *mv.v}
		}
	}
}
