package tooldoor

import (
	"sort"
	"strings"
	"unicode"
)

const DefaultFindLimit = 8

type FindResult struct {
	Server      string `json:"server"`
	Tool        string `json:"tool"`
	Signature   string `json:"signature"`
	Description string `json:"description,omitempty"`
	Allowed     bool   `json:"allowed"`
	Mode        string `json:"mode"`
	Reason      string `json:"reason"`
	Score       int    `json:"score"`
}

func Find(catalog Catalog, policy Policy, query string, limit int) []FindResult {
	words := queryWords(query)
	if len(words) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = DefaultFindLimit
	}
	var results []FindResult
	for _, server := range catalog.Servers {
		serverName := strings.ToLower(server.Name)
		for _, tool := range server.Tools {
			toolName := strings.ToLower(tool.Name)
			description := strings.ToLower(tool.Description)
			score := 0
			hits := 0
			for _, word := range words {
				hit := false
				if strings.Contains(toolName, word) {
					score += 4
					hit = true
				}
				if strings.Contains(serverName, word) {
					score += 3
					hit = true
				}
				if strings.Contains(description, word) {
					score++
					hit = true
				}
				if hit {
					hits++
				}
			}
			if hits == 0 {
				continue
			}
			score += hits * 2
			decision := policy.DecideCall(server.Name, tool.Name)
			reason := decision.Reason
			if decision.Act != nil {
				reason = "acts (" + decision.Act.MutationClass + ", " + decision.Act.Capability + "): call it alone with compound_tools_call; " + decision.Reason
			}
			results = append(results, FindResult{
				Server:      server.Name,
				Tool:        tool.Name,
				Signature:   Signature(server.Name, tool),
				Description: ShortDescription(tool.Description),
				Allowed:     decision.Kind != "refused",
				Mode:        decision.Kind,
				Reason:      reason,
				Score:       score,
			})
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].Allowed != results[j].Allowed {
			return results[i].Allowed
		}
		if results[i].Server != results[j].Server {
			return results[i].Server < results[j].Server
		}
		return results[i].Tool < results[j].Tool
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results
}

func queryWords(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	seen := map[string]bool{}
	var words []string
	for _, field := range fields {
		if len(field) < 2 || stopWords[field] || seen[field] {
			continue
		}
		seen[field] = true
		words = append(words, field)
	}
	return words
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "of": true, "to": true, "in": true, "on": true,
	"a": true, "an": true, "my": true, "me": true, "with": true, "from": true, "by": true,
}
