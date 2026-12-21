package mem

import (
	"regexp"
	"strings"
)

type recallField struct {
	request, value *regexp.Regexp
	preferred      string
}

var listingNumber = regexp.MustCompile(`(?i)\b(?:id)?[0-9]{7,}\b`)
var explicitPrice = regexp.MustCompile(`(?i)(one[- ]time|paid[- ]unlock|lifetime|\$[0-9]+(?:\.[0-9]+)?)`)
var productFields = []recallField{
	{regexp.MustCompile(`\b((app ?store|asc)( app)? (id|identifier|number|url|link|listing)|(on|in) (the )?app ?store)\b`), regexp.MustCompile(`(?i)(\b(app ?store|asc)( app)?[ :]*(id[ :]*)?|\bid|^)[0-9]{7,}\b`), "surfaces"},
	{regexp.MustCompile(`\bbundle (id|identifier)\b`), regexp.MustCompile(`(?i)\b(bundle|appstore):[a-z][a-z0-9.-]*\.[a-z0-9.-]+`), "surfaces"},
	{regexp.MustCompile(`\b(repo|repository|git|github)\b`), regexp.MustCompile(`(?i)(git@|(?:https?://)?(?:github|gitlab)\.com/)[^,\s]+`), "source_repo"},
	{regexp.MustCompile(`\b(source|folder|directory|path|checkout)\b`), regexp.MustCompile(`(^|[, ])(/|~/)[^, ]+/[^, ]*`), "surfaces"},
	{regexp.MustCompile(`\b(price|priced|pricing|cost|tier|subscription|monetization)\b`), regexp.MustCompile(`(?i)(\b(one[- ]time|subscription|paid unlock|lifetime|in-app purchase|iap)\b|\$[0-9]+(?:\.[0-9]+)?)`), "positioning"},
}

type fieldQuery struct {
	fields []recallField
	names  map[string]bool
}

func (s *Store) requestedFields(text string) fieldQuery {
	var q fieldQuery
	if len(text) > 2048 || listingNumber.MatchString(text) {
		return q
	}
	tokens := tokenizeQuery(text)
	words := strings.Join(tokens, " ")
	for _, f := range productFields {
		if f.request.MatchString(words) {
			q.fields = append(q.fields, f)
		}
	}
	if len(q.fields) == 0 {
		return q
	}
	phrases := map[string]bool{}
	for i := range tokens {
		var name string
		for _, part := range tokens[i:min(len(tokens), i+6)] {
			name += part
			if len(name) >= 4 {
				phrases[name] = true
			}
		}
	}
	q.names = phrases
	entities, err := s.Entities()
	if err != nil {
		return q
	}
	aliases := map[string]bool{}
	for _, e := range entities {
		name := productName(e.Slug)
		if name == "" || e.Visibility == "private" {
			continue
		}
		for _, a := range e.Aliases {
			alias := strings.Join(tokenizeQuery(a), "")
			if phrases[alias] {
				aliases[name] = true
			}
			if phrases[name] && len(alias) >= 4 {
				aliases[alias] = true
			}
		}
	}
	for name := range aliases {
		q.names[name] = true
	}
	return q
}

func productName(entity string) string {
	kind, name, ok := strings.Cut(entity, ":")
	if !ok || (kind != "product" && kind != "repo") {
		return ""
	}
	return strings.Join(tokenizeQuery(name), "")
}

func (q fieldQuery) matches(claims []Claim) bool {
	if len(q.fields) == 0 {
		return false
	}
	for _, c := range claims {
		if q.names[productName(c.Entity)] {
			return true
		}
	}
	return false
}

func (q fieldQuery) order(claims []Claim) int {
	next := 0
	for _, f := range q.fields {
		best, strength := -1, 0
		for i, c := range claims {
			if c.Visibility == "private" || !q.names[productName(c.Entity)] || !f.value.MatchString(c.Object) {
				continue
			}
			score := 1
			if c.Predicate == f.preferred {
				score = 2
			}
			if f.preferred == "positioning" && explicitPrice.MatchString(c.Object) {
				score++
			}
			if score > strength {
				best, strength = i, score
			}
		}
		if best < next {
			continue
		}
		c := claims[best]
		copy(claims[next+1:best+1], claims[next:best])
		claims[next] = c
		next++
	}
	return next
}

type ProductReference struct {
	ClaimID   string `json:"claim_id"`
	Entity    string `json:"entity"`
	Predicate string `json:"predicate"`
	Value     string `json:"value"`
	ValidFrom string `json:"valid_from"`
}

func (s *Store) ProductReferences(text string) ([]ProductReference, error) {
	q := s.requestedFields(text)
	if len(q.fields) == 0 {
		return nil, nil
	}
	v, err := s.CurrentView()
	if err != nil {
		return nil, err
	}
	var eligible []Claim
	for _, c := range v.claims {
		if !q.names[productName(c.Entity)] || !oneOf(c.Visibility, []string{"ambient", "operational", "contextual", "world", "public"}) {
			continue
		}
		switch c.Predicate {
		case "surfaces", "source_repo", "git_root", "release_cycle", "positioning", "release_app_store_connect_app_id":
			eligible = append(eligible, c)
		}
	}
	count := q.order(eligible)
	var out []ProductReference
	for _, c := range eligible[:count] {
		var excerpts []string
		for _, field := range q.fields {
			if match := field.value.FindString(c.Object); match != "" {
				if field.preferred == "positioning" && c.Predicate == "positioning" {
					excerpts = []string{c.Object}
					break
				}
				excerpts = append(excerpts, strings.TrimLeft(match, ", "))
			}
		}
		value := strings.Join(excerpts, ", ")
		out = append(out, ProductReference{ClaimID: c.ID, Entity: c.Entity, Predicate: c.Predicate, Value: value, ValidFrom: c.ValidFrom})
	}
	return out, nil
}
