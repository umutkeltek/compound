package product

import (
	"encoding/json"
	"maps"
	"testing"
)

func pdlaw2ShareBuckets(rows []AdRow) map[string]float64 {
	buckets := make(map[string]float64)
	for _, r := range rows {
		switch {
		case r.Currency != "":
			buckets[r.Currency] += r.Spend
		case r.Spend != 0 || r.Revenue != 0:
			buckets[adsCurrencyUnknown] += r.Spend
		}
	}
	return buckets
}

func TestLaw_AdsProjection_PlatformShareSpendIsOneCurrency(t *testing.T) {
	c := pdlawStart(t)
	row := func(id, currency string, spend float64) AdRow {
		return AdRow{ID: "adrow_share_" + id, Platform: "google_ads", ProductID: "product:alpha", CampaignID: "camp-" + id, Date: pdlawDay(0), Currency: currency, Spend: spend, Impressions: 10}
	}
	usd, eur, jpy, zero := row("1", "USD", 100), row("2", "EUR", 100), row("3", "JPY", 700), row("4", "EUR", 0)
	otherPlatform := eur
	otherPlatform.Platform = "other"
	ledgers := [][]AdRow{
		{usd, eur},
		{usd, eur, jpy},
		{usd, zero},
		{zero},
		{usd, row("2", "", 100)},
		{usd, otherPlatform},
	}
	for i := 0; i < c.iterations(60); i++ {
		ledgers = append(ledgers, pdlaw2ProjectionRows(c))
	}
	start, end, _ := pdlaw2Window()
	for _, rows := range ledgers {
		home := t.TempDir()
		pdlaw2WriteLedger(t, home, rows)
		proj := pdlaw2Project(c, home, "", "")
		window := make([]AdRow, 0, len(rows))
		for _, r := range rows {
			if r.Date >= start && r.Date <= end {
				window = append(window, r)
			}
		}
		for _, product := range proj.Products {
			var productRows []AdRow
			byPlatform := make(map[string][]AdRow)
			for _, r := range window {
				if r.ProductID == product.ProductID {
					byPlatform[r.Platform] = append(byPlatform[r.Platform], r)
					productRows = append(productRows, r)
				}
			}
			if len(product.ByPlatform) != len(byPlatform) {
				c.fatalf("product %s has %d platform shares; want %d for rows %s", product.ProductID, len(product.ByPlatform), len(byPlatform), pdlawJSON(t, rows))
			}
			for _, share := range product.ByPlatform {
				mine, ok := byPlatform[share.Platform]
				if !ok {
					c.fatalf("product %s has an unexpected or duplicate platform share for %s", product.ProductID, share.Platform)
				}
				delete(byPlatform, share.Platform)
				var wire struct{ Spend json.RawMessage }
				if err := json.Unmarshal([]byte(pdlawJSON(t, share)), &wire); err != nil {
					t.Fatal(err)
				}
				buckets := pdlaw2ShareBuckets(mine)
				if len(buckets) > 1 {
					if len(wire.Spend) > 0 || share.Share != 0 {
						c.fatalf("product %s platform %s prints spend %s and share %v for currency buckets %v; want spend omitted and share withheld", product.ProductID, share.Platform, wire.Spend, share.Share, buckets)
					}
				} else {
					var spend float64
					for _, amount := range buckets {
						spend += amount
					}
					if string(wire.Spend) != pdlawJSON(t, spend) {
						c.fatalf("product %s platform %s prints spend %s; want %v", product.ProductID, share.Platform, wire.Spend, spend)
					}
				}
			}
			if buckets := pdlaw2ShareBuckets(productRows); len(buckets) > 1 && !maps.Equal(product.Totals.SpendByCurrency, buckets) {
				c.fatalf("product %s has currency buckets %v; want %v", product.ProductID, product.Totals.SpendByCurrency, buckets)
			}
		}
		for _, platform := range proj.Platforms {
			var platformRows []AdRow
			for _, r := range window {
				if r.Platform == platform.Platform {
					platformRows = append(platformRows, r)
				}
			}
			if buckets := pdlaw2ShareBuckets(platformRows); len(buckets) > 1 && !maps.Equal(platform.Totals.SpendByCurrency, buckets) {
				c.fatalf("platform %s has currency buckets %v; want %v", platform.Platform, platform.Totals.SpendByCurrency, buckets)
			}
		}
	}
}
