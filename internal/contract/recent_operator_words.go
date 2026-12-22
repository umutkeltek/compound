package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

const RecentOperatorWordsRelPath = "state/operator-statements/ledger.jsonl"

const (
	recentOperatorWordsHeader = "His words, last 72 h"
	recentOperatorWordsTail   = 2 << 20
	RecentOperatorWordsBudget = 640
)

type operatorStatement struct {
	ID        string `json:"id"`
	Version   int    `json:"v"`
	Date      string `json:"date"`
	Words     string `json:"words"`
	Class     string `json:"class"`
	SeedType  string `json:"seed_type"`
	Retracted bool   `json:"retracted"`
	Source    struct {
		Time    string `json:"time"`
		Harness string `json:"harness"`
	} `json:"source"`
	at time.Time
}

func readRecentOperatorWords(home string, now time.Time) []operatorStatement {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	f, err := os.Open(filepath.Join(home, RecentOperatorWordsRelPath))
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	start := max(0, info.Size()-recentOperatorWordsTail)
	if start > 0 {
		start--
	}
	data := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(data, start); err != nil {
		return nil
	}
	if start > 0 {
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	latest := map[string]operatorStatement{}
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		var row operatorStatement
		if json.Unmarshal(line, &row) == nil && row.ID != "" && row.Version >= latest[row.ID].Version {
			latest[row.ID] = row
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-72 * time.Hour)
	var rows []operatorStatement
	for _, row := range latest {
		if row.Retracted || row.SeedType != "" || row.Source.Harness == "seed" {
			continue
		}
		var until time.Time
		row.at, until = statementTime(row, now.Location())
		if row.at.After(now) || until.Before(cutoff) {
			continue
		}
		if row.Words = sanitizeBriefText(row.Words); row.Words != "" {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if !a.at.Equal(b.at) {
			return a.at.After(b.at)
		}
		return a.ID > b.ID
	})
	seen := map[string]int{}
	unique := rows[:0]
	for _, row := range rows {
		key := operatorWordsKey(row.Words)
		if i, ok := seen[key]; ok {
			if row.priority() > unique[i].priority() {
				unique[i].Class = row.Class
			}
			continue
		}
		seen[key] = len(unique)
		unique = append(unique, row)
	}
	return unique
}

func statementTime(row operatorStatement, local *time.Location) (start, end time.Time) {
	sourceZone := local
	if row.Source.Harness == "his-words" {
		sourceZone = time.UTC
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04"} {
		if at, err := time.ParseInLocation(layout, row.Source.Time, sourceZone); err == nil {
			return at, at
		}
	}
	at, _ := time.ParseInLocation(time.DateOnly, row.Date, local)
	return at, at.AddDate(0, 0, 1).Add(-time.Nanosecond)
}

func (s operatorStatement) priority() int {
	switch s.Class {
	case "decision", "correction":
		return 2
	case "constraint", "permission":
		return 1
	}
	return 0
}

func RecentOperatorWords(home string, now time.Time, budget int) string {
	rows := readRecentOperatorWords(home, now)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].priority() > rows[j].priority() })
	return renderOperatorWords(rows, budget)
}

func MatchingOperatorWords(home, task string, now time.Time) string {
	return renderOperatorWords(matchingOperatorWords(home, task, now), RecentOperatorWordsBudget)
}

func matchingOperatorWords(home, task string, now time.Time) []operatorStatement {
	prompt := operatorWordsSearchText(sanitizeBriefText(promptRecallText(task)))
	query := briefTokens(prompt)
	if len(query) < 2 {
		return nil
	}
	rows := readRecentOperatorWords(home, now)
	docs := make([]briefDoc, 0, len(rows))
	byID := make(map[string]operatorStatement, len(rows))
	for _, row := range rows {
		words := operatorWordsSearchText(row.Words)
		if words == prompt {
			continue
		}
		docs = append(docs, briefDoc{key: row.ID, text: words, seq: row.at.Unix(), weight: 1 + 0.1*float64(row.priority())})
		byID[row.ID] = row
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: 2, relative: 0.6})
	picks := make([]operatorStatement, 0, min(3, len(ranked)))
	for _, doc := range ranked[:min(3, len(ranked))] {
		picks = append(picks, byID[doc.key])
	}
	return picks
}

var operatorCountryAliases = strings.NewReplacer("türkiye", "turkey", "turkiye", "turkey")
var operatorOpenAITranscription = regexp.MustCompile(`\bopen[ -]air (api|accounts?|credits?|keys?|limits?|models?|quotas?|usage)\b`)

func operatorWordsSearchText(s string) string {
	s = operatorCountryAliases.Replace(strings.ToLower(s))
	return operatorOpenAITranscription.ReplaceAllString(s, "openai ${1}")
}

func operatorWordsKey(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ")
}

func renderOperatorWords(rows []operatorStatement, budget int) string {
	var b strings.Builder
	shown := 0
	for _, row := range rows {
		date := row.Date
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			date = row.at.Format(time.DateOnly)
		}
		if row.priority() > 0 {
			date += " [" + row.Class + "]"
		}
		line := fmt.Sprintf("\n- %s %q", date, clipBytes(row.Words, 210))
		if b.Len() == 0 && len(recentOperatorWordsHeader)+len(line) <= budget {
			b.WriteString(recentOperatorWordsHeader)
		}
		if b.Len() != 0 && b.Len()+len(line) <= budget {
			b.WriteString(line)
			shown++
		}
	}
	if shown > 0 && shown < len(rows) {
		line := fmt.Sprintf("\n(+%d more recent statements)", len(rows)-shown)
		if b.Len()+len(line) <= budget {
			b.WriteString(line)
		}
	}
	return b.String()
}
