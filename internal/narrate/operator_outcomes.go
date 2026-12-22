package narrate

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"compound/internal/contract"
	"compound/internal/product"
	"compound/internal/reviewartifact"
)

type statementRow struct {
	ID        string `json:"id"`
	Version   int    `json:"v"`
	Date      string `json:"date"`
	Class     string `json:"class"`
	Family    string `json:"family"`
	Words     string `json:"words"`
	Retracted bool   `json:"retracted"`
	Source    struct {
		Ref string `json:"ref"`
	} `json:"source"`
	Job struct {
		Row     string `json:"row"`
		Verdict string `json:"verdict"`
		Result  string `json:"result"`
	} `json:"job"`
}

type operatorOutcomes struct {
	bySource map[string][]string
	byQuote  map[string][]string
	dates    map[string]string
	byID     map[string][]Outcome
	warnings []string
}

var (
	dueWordsKey   = regexp.MustCompile(`^words-([a-z][a-z0-9_.-]*)-\d{4}-\d{2}-\d{2}$`)
	dueOpenStatus = regexp.MustCompile(`^(?:open|started|waiting|blocked)(?:$|[,: ])`)
	dueWordsLead  = regexp.MustCompile(`^Family \S+\. Read the current sentence packet at .+?\. Lead ([SNL][0-9-]+) \(operator quote\):`)
	dueWordsDone  = regexp.MustCompile(`^done .+?: words (pass|failed)\b`)
	dueSentence   = regexp.MustCompile("(?m)^[-* \\t`]*SENTENCE:[ \\t]*`?([SNL][0-9-]+)`?[ \\t]*$")
	dueResult     = regexp.MustCompile(`(?m)^[-* \t]*RESULT:[ \t]*(.+)$`)
)

func loadOperatorOutcomes(homePath string) (operatorOutcomes, error) {
	out := operatorOutcomes{
		bySource: map[string][]string{}, byQuote: map[string][]string{}, dates: map[string]string{}, byID: map[string][]Outcome{},
	}
	ledger := filepath.Join(homePath, contract.RecentOperatorWordsRelPath)
	ledgerDir := os.Getenv("OPERATOR_STATEMENTS_DIR")
	if ledgerDir != "" {
		ledger = filepath.Join(ledgerDir, "ledger.jsonl")
	}
	rows := map[string]statementRow{}
	warnings, err := readNarrateRows(ledger, func(row statementRow) {
		if row.ID != "" && row.Version >= rows[row.ID].Version {
			rows[row.ID] = row
		}
	})
	out.warnings = append(out.warnings, warnings...)
	if err != nil && (!os.IsNotExist(err) || ledgerDir != "") {
		out.warnings = append(out.warnings, "operator statements ledger could not be read: "+err.Error())
	}
	for id, row := range rows {
		if row.Retracted {
			continue
		}
		if key := quoteKey(row.Words); key != "" {
			out.byQuote[key] = append(out.byQuote[key], id)
		}
		out.dates[id] = row.Date
		if row.Source.Ref != "" {
			out.bySource[row.Source.Ref] = append(out.bySource[row.Source.Ref], id)
		}
		if row.Job.Row == "" {
			continue
		}
		state := ""
		switch row.Job.Verdict {
		case "PASS":
			state = "completed"
		case "FAILED", "RETRY":
			state = "failed"
		}
		if state != "" {
			out.byID[id] = append(out.byID[id], Outcome{ID: row.Job.Row, State: state,
				Summary: reviewartifact.FirstNonEmpty(row.Job.Result, "Nightly reader recorded a result")})
		}
	}

	duePath := os.Getenv("COS_DUE_FILE")
	if duePath == "" {
		cfg, err := product.LoadPageConfig(homePath)
		if err != nil && !os.IsNotExist(err) {
			return out, err
		}
		duePath = cfg.Due
	}
	if duePath == "" {
		return out, nil
	}
	type dueRow struct {
		Key    string `json:"key"`
		What   string `json:"what"`
		Status string `json:"status"`
	}
	warnings, err = readNarrateRows(duePath, func(row dueRow) {
		key := dueWordsKey.FindStringSubmatch(row.Key)
		if len(key) != 2 {
			return
		}
		lead := dueWordsLead.FindStringSubmatch(row.What)
		status := strings.ToLower(strings.TrimSpace(row.Status))
		if verdict := dueWordsDone.FindStringSubmatch(status); len(verdict) == 2 {
			out.addDueResult(duePath, row.Key, key[1], verdict[1], lead, rows)
			return
		}
		if len(lead) != 2 || !dueOpenStatus.MatchString(status) {
			return
		}
		if row, ok := rows[lead[1]]; !ok || row.Retracted {
			return
		}
		out.byID[lead[1]] = append(out.byID[lead[1]], Outcome{
			ID: row.Key, State: "queued", Summary: "Nightly reader queued this for the chief of staff",
		})
	})
	out.warnings = append(out.warnings, warnings...)
	if err != nil {
		out.warnings = append(out.warnings, "configured Due queue could not be read: "+err.Error())
	}
	return out, nil
}

func (out *operatorOutcomes) addDueResult(duePath, key, family, verdict string, lead []string, rows map[string]statementRow) {
	path := filepath.Join(filepath.Dir(duePath), "..", "product-loop", "artifacts", key, "family-run.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	sentence := dueSentence.FindSubmatch(data)
	result := dueResult.FindSubmatch(data)
	if len(sentence) != 2 || len(result) != 2 {
		return
	}
	id := string(sentence[1])
	row := rows[id]
	isLead := len(lead) == 2 && lead[1] == id
	if row.ID == "" || row.Retracted || (row.Class != "need" && row.Class != "correction") ||
		(row.Family != family && !isLead) || row.Job.Row == key {
		return
	}
	summary := reviewartifact.ShortLabel(string(result[1]), 150)
	if summary == "" {
		return
	}
	state := "completed"
	if verdict == "failed" {
		state = "failed"
	}
	out.byID[id] = append(out.byID[id], Outcome{ID: key, State: state, Summary: summary})
}

func (out operatorOutcomes) forArrival(item Arrival) []Outcome {
	if item.quote == "" {
		return nil
	}
	matches := out.byQuote[quoteKey(item.quote)]
	for _, ref := range item.Refs {
		ids := out.bySource[ref]
		if len(ids) == 1 && containsID(matches, ids[0]) {
			return out.byID[ids[0]]
		}
		if len(ids) > 0 || strings.HasPrefix(ref, "his-words:") {
			return nil
		}
	}
	if len(matches) == 1 && out.dates[matches[0]] == item.ArrivedAt.UTC().Format(time.DateOnly) {
		return out.byID[matches[0]]
	}
	return nil
}

func containsID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func quoteKey(quote string) string {
	return strings.Join(strings.Fields(quote), " ")
}

func readNarrateRows[T any](path string, apply func(T)) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 32*1024), 4<<20)
	var warnings []string
	for line := 1; scanner.Scan(); line++ {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var row T
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			warnings = append(warnings, fmt.Sprintf("read %s line %d: %v", filepath.Base(path), line, err))
			continue
		}
		apply(row)
	}
	return warnings, scanner.Err()
}
