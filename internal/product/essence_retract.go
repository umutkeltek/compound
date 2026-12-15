package product

import (
	"path/filepath"
	"sort"
	"strings"

	"compound/internal/mem"
)

func essenceRetractions(store *mem.Store, bundle Bundle, declared []mem.Candidate, sourcePath string) ([]mem.Candidate, []string, error) {
	if bundle.contractSourced || len(declared) == 0 {
		return nil, nil, nil
	}
	view, err := store.CurrentView()
	if err != nil {
		return nil, nil, err
	}
	emitted := map[string]bool{}
	for _, c := range declared {
		emitted[c.Predicate] = true
	}
	current := map[string]bool{}
	for _, c := range view.Claims() {
		if c.Entity == bundle.Product.ID && retractable(c.Predicate) && !emitted[c.Predicate] {
			current[c.Predicate] = true
		}
	}
	predicates := make([]string, 0, len(current))
	for predicate := range current {
		predicates = append(predicates, predicate)
	}
	sort.Strings(predicates)
	object := "retracted: not declared by product-registry:" + filepath.Base(sourcePath)
	template := declared[0]
	retractions := make([]mem.Candidate, 0, len(predicates))
	for _, predicate := range predicates {
		c := template
		c.Predicate = predicate
		c.Object = object
		c.SnippetHash = stableID("prod_snip_", bundle.Product.ID, predicate, object)
		c.Visibility = "retired"
		retractions = append(retractions, c)
	}
	return retractions, predicates, nil
}

func retractable(predicate string) bool {
	return strings.HasPrefix(predicate, "form.") || strings.HasPrefix(predicate, "learned.") || strings.HasPrefix(predicate, "taste.")
}
