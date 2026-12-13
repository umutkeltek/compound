package product

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

type growthCutoff string

func growthKnownBy(day time.Time) growthCutoff {
	if day.IsZero() {
		return ""
	}
	return growthCutoff(growthDayStr(day))
}

func (cutoff growthCutoff) includes(collected string) bool {
	if cutoff == "" {
		return true
	}
	day, ok := parseGrowthDay(collected)
	if !ok {
		t, err := time.Parse(time.RFC3339, collected)
		if err != nil {
			return false
		}
		day = t.UTC()
	}
	return day.Format(time.DateOnly) <= string(cutoff)
}

func (cutoff growthCutoff) fileAvailable(path string) bool {
	if cutoff == "" {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && cutoff.includes(info.ModTime().UTC().Format(time.DateOnly))
}

func (cutoff growthCutoff) reportFile(path string) bool {
	folder := filepath.Base(filepath.Dir(path))
	if _, dated := parseGrowthDay(folder); dated {
		return cutoff.includes(folder)
	}
	return cutoff.fileAvailable(path)
}

func (cutoff growthCutoff) sales(rows []growthSalesRow, index []ascSalesDayIndexRow) ([]growthSalesRow, []ascSalesDayIndexRow) {
	if cutoff == "" {
		return rows, index
	}
	dates := map[string]string{}
	for _, d := range index {
		dates[d.Date] = max(dates[d.Date], d.FetchedOn)
	}
	rows = slices.DeleteFunc(rows, func(r growthSalesRow) bool {
		return !cutoff.includes(salesCollected(r.FetchedOn, dates[r.Date]))
	})
	index = slices.DeleteFunc(index, func(d ascSalesDayIndexRow) bool {
		return !cutoff.includes(d.FetchedOn) || !cutoff.includes(dates[d.Date])
	})
	return rows, index
}

func salesCollected(rowDate, indexDate string) string {
	if rowDate != "" {
		return rowDate
	}
	return indexDate
}
