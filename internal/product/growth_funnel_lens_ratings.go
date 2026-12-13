package product

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

const growthLensRatingsSchema = "compound.asc_ratings_summary.v1"

var growthLensRatingsRel = filepath.Join("private", "metrics", "raw", "asc-ratings")

var growthLensRatingsFileRE = regexp.MustCompile(`^ratings-(\d+)-(\d{4}-\d{2}-\d{2})\.json$`)

type GrowthLensRatings struct {
	Date      string                     `json:"date"`
	Since     string                     `json:"since"`
	Count     int                        `json:"count"`
	Average   *float64                   `json:"average"`
	ByCountry []GrowthLensRatingsCountry `json:"by_country"`
	Daily     []GrowthLensRatingsDay     `json:"daily"`
}

type GrowthLensRatingsCountry struct {
	Country string   `json:"country"`
	Count   int      `json:"count"`
	Average *float64 `json:"average"`
}

type GrowthLensRatingsDay struct {
	Date    string   `json:"date"`
	Count   int      `json:"count"`
	Average *float64 `json:"average"`
}

type growthLensRatingFile struct {
	count     int
	average   *float64
	countries []GrowthLensRatingsCountry
	inDayDir  bool
	fronts    map[string]growthLensRatingFront
}

type growthLensRatingsJSON struct {
	SchemaVersion string          `json:"schema_version"`
	Date          string          `json:"date"`
	ASCAppID      string          `json:"asc_app_id"`
	RatingCount   *float64        `json:"rating_count"`
	AverageRating *float64        `json:"average_rating"`
	ByStorefront  json.RawMessage `json:"by_storefront"`
	Checked       []string        `json:"storefronts_checked"`
	Failed        []string        `json:"storefronts_failed"`
}

type growthLensRatingsStorefront struct {
	Country string   `json:"country"`
	Average *float64 `json:"average"`
	Count   *float64 `json:"count"`
}

func loadGrowthLensRatings(homePath string, cutoff growthCutoff) (map[string]map[string]growthLensRatingFile, error) {
	out := map[string]map[string]growthLensRatingFile{}
	root := filepath.Join(homePath, growthLensRatingsRel)
	dirs, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, dir := range dirs {
		if !dir.IsDir() || !cutoff.includes(dir.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			m := growthLensRatingsFileRE.FindStringSubmatch(f.Name())
			if m == nil || f.IsDir() {
				continue
			}
			if _, ok := parseGrowthDay(m[2]); !ok {
				continue
			}
			b, err := os.ReadFile(filepath.Join(root, dir.Name(), f.Name()))
			if err != nil {
				continue
			}
			parsed, ok := parseGrowthLensRatings(b, m[1], m[2])
			if !ok {
				continue
			}
			parsed.inDayDir = dir.Name() == m[2]
			if out[m[1]] == nil {
				out[m[1]] = map[string]growthLensRatingFile{}
			}
			if prev, seen := out[m[1]][m[2]]; seen && prev.inDayDir && !parsed.inDayDir {
				continue
			}
			out[m[1]][m[2]] = parsed
		}
	}
	return out, nil
}

func parseGrowthLensRatings(b []byte, appID, day string) (growthLensRatingFile, bool) {
	var doc growthLensRatingsJSON
	if json.Unmarshal(b, &doc) != nil || doc.SchemaVersion != growthLensRatingsSchema || doc.RatingCount == nil || *doc.RatingCount < 0 {
		return growthLensRatingFile{}, false
	}
	if (doc.ASCAppID != "" && doc.ASCAppID != appID) || (doc.Date != "" && doc.Date != day) {
		return growthLensRatingFile{}, false
	}
	out := growthLensRatingFile{count: int(math.Round(*doc.RatingCount)), countries: []GrowthLensRatingsCountry{}, fronts: map[string]growthLensRatingFront{}}
	if doc.AverageRating != nil && out.count > 0 {
		out.average = growthLensRounded(*doc.AverageRating, 2)
	}
	failed := map[string]bool{}
	for _, code := range doc.Failed {
		failed[code] = true
	}
	for _, code := range doc.Checked {
		if code != "" && !failed[code] {
			out.fronts[code] = growthLensRatingFront{}
		}
	}
	raw := bytes.TrimSpace(doc.ByStorefront)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return out, true
	}
	var fronts []growthLensRatingsStorefront
	if json.Unmarshal(raw, &fronts) != nil {
		return growthLensRatingFile{}, false
	}
	for _, f := range fronts {
		if f.Country != "" && f.Count != nil && *f.Count >= 0 && !failed[f.Country] {
			front := growthLensRatingFront{count: int(math.Round(*f.Count))}
			if f.Average != nil && front.count > 0 {
				avg := *f.Average
				front.average = &avg
			}
			out.fronts[f.Country] = front
		}
		if f.Country == "" || f.Count == nil || *f.Count <= 0 {
			continue
		}
		c := GrowthLensRatingsCountry{Country: f.Country, Count: int(math.Round(*f.Count))}
		if f.Average != nil {
			c.Average = growthLensRounded(*f.Average, 2)
		}
		out.countries = append(out.countries, c)
	}
	return out, true
}

func growthLensRatingsSum(files []growthLensRatingFile) (int, *float64) {
	count, weighted, weight := 0, 0.0, 0
	for _, f := range files {
		count += f.count
		if f.average != nil && f.count > 0 {
			weighted += *f.average * float64(f.count)
			weight += f.count
		}
	}
	if weight == 0 {
		return count, nil
	}
	return count, growthLensRounded(weighted/float64(weight), 2)
}

func growthLensRatingsFor(files map[string]map[string]growthLensRatingFile, ids []string, asOf string) *GrowthLensRatings {
	byDay := map[string][]growthLensRatingFile{}
	for _, id := range ids {
		for day, f := range files[id] {
			if day <= asOf {
				byDay[day] = append(byDay[day], f)
			}
		}
	}
	if len(byDay) == 0 {
		return nil
	}
	days := growthSortedKeys(byDay)
	out := &GrowthLensRatings{Since: days[0], Date: days[len(days)-1], ByCountry: []GrowthLensRatingsCountry{}, Daily: []GrowthLensRatingsDay{}}
	for _, d := range days {
		count, avg := growthLensRatingsSum(byDay[d])
		out.Daily = append(out.Daily, GrowthLensRatingsDay{Date: d, Count: count, Average: avg})
	}
	newest := byDay[out.Date]
	out.Count, out.Average = growthLensRatingsSum(newest)
	merged := map[string][]growthLensRatingFile{}
	for _, f := range newest {
		for _, c := range f.countries {
			merged[c.Country] = append(merged[c.Country], growthLensRatingFile{count: c.Count, average: c.Average})
		}
	}
	for _, code := range growthSortedKeys(merged) {
		count, avg := growthLensRatingsSum(merged[code])
		out.ByCountry = append(out.ByCountry, GrowthLensRatingsCountry{Country: code, Count: count, Average: avg})
	}
	sort.SliceStable(out.ByCountry, func(i, j int) bool { return out.ByCountry[i].Count > out.ByCountry[j].Count })
	return out
}
