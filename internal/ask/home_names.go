package ask

import (
	"strings"

	"compound/internal/mem"
	"compound/internal/product"
)

// LoadProductNames reads product names from the product registry in the
// ledger: every product entity's slug and aliases (display names live
// there), folded to the one group id the product goes by everywhere
// (product.WhereAll joins separators, renames and app identifiers).
func LoadProductNames(homePath string) ([]Name, error) {
	store, err := mem.OpenScan(homePath)
	if err != nil {
		return nil, err
	}
	entities, err := store.Entities()
	if err != nil {
		return nil, err
	}
	group := map[string]string{}
	if all, err := product.WhereAll(store); err == nil {
		for _, r := range all {
			for _, m := range r.Members {
				group[m] = r.GroupID
			}
		}
	}
	byID := map[string]*Name{}
	var order []string
	for _, e := range entities {
		if e.Kind != "product" || !strings.HasPrefix(e.Slug, "product:") {
			continue
		}
		id := e.Slug
		if g := group[e.Slug]; g != "" {
			id = g
		}
		n := byID[id]
		if n == nil {
			n = &Name{ID: id, Kind: KindProduct, Source: "ledger product registry"}
			byID[id] = n
			order = append(order, id)
		}
		n.Spellings = append(n.Spellings, e.Slug)
		n.Spellings = append(n.Spellings, e.Aliases...)
	}
	out := make([]Name, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out, nil
}

// HomeNames gathers every private name the home holds. A source that cannot
// be read is reported in problems and skipped; it never stops the answer.
func HomeNames(homePath string) (names []Name, aliases []PrivateAlias, problems []string) {
	add := func(source string, got []Name, err error) {
		if err != nil {
			problems = append(problems, source+": "+err.Error())
			return
		}
		names = append(names, got...)
	}
	products, err := LoadProductNames(homePath)
	add("product registry", products, err)
	machines, err := LoadInventoryMachines(homePath)
	add("inventory", machines, err)
	doors, err := LoadDoorNames(homePath)
	add("door map", doors, err)
	private, err := LoadPrivateNames(homePath)
	if err != nil {
		problems = append(problems, err.Error())
	} else {
		names = append(names, private.Names...)
		aliases = private.Aliases
	}
	sortNames(names)
	return names, aliases, problems
}
