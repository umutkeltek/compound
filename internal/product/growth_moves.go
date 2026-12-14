package product

import (
	"fmt"
	"sort"
	"strings"
)

const growthMaxMoves = 5

var growthMoveKinds = map[string]bool{
	"refresh_data": true, "set_profile": true, "connect_data": true, "record_answer": true,
	"assess": true, "review_hypothesis": true, "run_experiment": true,
}

func growthBrief(productID, areaID string) string {
	return fmt.Sprintf("compound product growth --product %s --area %s", productID, areaID)
}

func growthApplies(status string) bool {
	switch status {
	case GrowthMeasured, GrowthPartial, GrowthStale, GrowthBlind:
		return true
	}
	return false
}

func (c *growthAreaCatalog) unblocks(status map[string]string) map[string]int {
	dependents := map[string][]string{}
	for _, a := range c.Areas {
		for _, n := range a.Needs {
			dependents[n] = append(dependents[n], a.ID)
		}
	}
	out := map[string]int{}
	for _, a := range c.Areas {
		seen := map[string]bool{}
		queue := append([]string{}, dependents[a.ID]...)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if seen[id] {
				continue
			}
			seen[id] = true
			queue = append(queue, dependents[id]...)
		}
		for id := range seen {
			if growthApplies(status[id]) {
				out[a.ID]++
			}
		}
	}
	return out
}

func (c growthCtx) nextMoves(g *growthGroup, app GrowthApp) []GrowthNextMove {
	status := map[string]string{}
	index := map[string]int{}
	titles := map[string]string{}
	for i, a := range app.Audit {
		status[a.AreaID] = a.Status
		index[a.AreaID] = i
		titles[a.AreaID] = a.Title
	}
	unblocks := c.cat.unblocks(status)
	ordered := append([]GrowthAudit{}, app.Audit...)
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if unblocks[a.AreaID] != unblocks[b.AreaID] {
			return unblocks[a.AreaID] > unblocks[b.AreaID]
		}
		return index[a.AreaID] < index[b.AreaID]
	})

	var out []GrowthNextMove
	add := func(m GrowthNextMove) {
		if len(out) < growthMaxMoves {
			out = append(out, m)
		}
	}
	move := func(a GrowthAudit, kind, title, why string) GrowthNextMove {
		return GrowthNextMove{
			AreaID: a.AreaID, AreaIDs: []string{a.AreaID}, Kind: kind, Title: title, Why: why, Unblocks: unblocks[a.AreaID],
			BlockedBy: append([]string{}, a.BlockedBy...), Branch: a.Branch, Skills: append([]string{}, a.Skills...),
			Brief: growthBrief(app.ProductID, a.AreaID),
		}
	}
	gapWhy := func(a GrowthAudit) string {
		why := a.Summary
		if n := unblocks[a.AreaID]; n > 0 {
			why += " " + growthCount(float64(n), "other area needs", "other areas need") + " it first."
		}
		return why
	}

	sourceAreas := map[string][]GrowthAudit{}
	for _, a := range app.Audit {
		if a.Status == GrowthStale && !a.assessment && len(a.stale) > 0 {
			key := growthStaleName(a.stale)
			sourceAreas[key] = append(sourceAreas[key], a)
		}
	}
	refreshed := map[string]bool{}
	for _, a := range ordered {
		if a.Status != GrowthStale {
			continue
		}
		if a.assessment || len(a.stale) == 0 {
			title := growthMoveTitle("Refresh data", a.Title)
			if a.assessment {
				title = growthMoveTitle("Assess again", a.Title)
			}
			m := move(a, "refresh_data", title, gapWhy(a))
			m.BlockedBy = []string{}
			add(m)
			continue
		}
		key := growthStaleName(a.stale)
		if refreshed[key] {
			continue
		}
		refreshed[key] = true
		areas := sourceAreas[key]
		ids := make([]string, 0, len(areas))
		for _, x := range areas {
			ids = append(ids, x.AreaID)
		}
		m := move(areas[0], "refresh_data", "Refresh "+key, growthRefreshWhy(areas))
		m.AreaIDs = ids
		m.Unblocks = 0
		for _, id := range c.cat.dependents(ids...) {
			if growthApplies(status[id]) {
				m.Unblocks++
			}
		}
		m.BlockedBy = []string{}
		add(m)
	}
	if m, ok := c.setProfileMove(app); ok {
		add(m)
	}
	gap := func(a GrowthAudit) bool { return a.Status == GrowthBlind || a.Status == GrowthPartial }
	for _, a := range ordered {
		if !gap(a) || len(a.BlockedBy) > 0 {
			continue
		}
		switch a.gap {
		case "connect_data":
			add(move(a, "connect_data", growthMoveTitle("Connect data", a.Title), gapWhy(a)))
		case "record_answer":
			add(move(a, "record_answer", growthMoveTitle("Record the answer", a.Title), gapWhy(a)))
		default:
			add(move(a, "assess", growthMoveTitle("Assess", a.Title), gapWhy(a)))
		}
	}
	for _, a := range ordered {
		if a.Status != GrowthMeasured {
			continue
		}
		if c.openHypothesisFor(g, app, a.AreaID) {
			add(move(a, "review_hypothesis", growthMoveTitle("Review the hypothesis", a.Title), a.Summary))
		} else {
			add(move(a, "run_experiment", growthMoveTitle("Run an experiment", a.Title), a.Summary))
		}
	}
	for _, a := range ordered {
		if !gap(a) || len(a.BlockedBy) == 0 {
			continue
		}
		var needs []string
		for _, n := range a.BlockedBy {
			needs = append(needs, titles[n])
		}
		kind := a.gap
		if kind == "" {
			kind = "assess"
		}
		add(move(a, kind, growthMoveTitle("Assess", a.Title), "Needs "+growthAnd(needs)+" first. "+a.Summary))
	}
	if out == nil {
		out = []GrowthNextMove{}
	}
	return out
}

func growthMoveTitle(verb, area string) string { return verb + ": " + area }

func growthStaleName(stale []growthStaleSource) string {
	names := make([]string, 0, len(stale))
	for _, s := range stale {
		names = append(names, s.source)
	}
	return strings.Join(names, " and ")
}

func growthRefreshWhy(areas []GrowthAudit) string {
	oldest, newest := "", ""
	titles := make([]string, 0, 3)
	for i, a := range areas {
		for _, s := range a.stale {
			if oldest == "" || s.date < oldest {
				oldest = s.date
			}
			if s.date > newest {
				newest = s.date
			}
		}
		if i < 3 {
			titles = append(titles, a.Title)
		}
	}
	list := strings.Join(titles, ", ")
	if rest := len(areas) - len(titles); rest > 0 {
		list += fmt.Sprintf(" and %d more", rest)
	}
	when := "The last data is from " + oldest + "."
	if newest != oldest {
		when = fmt.Sprintf("The data stopped between %s and %s.", oldest, newest)
	}
	return fmt.Sprintf("%s %s it: %s.", when, growthCount(float64(len(areas)), "area uses", "areas use"), list)
}

func (c growthCtx) setProfileMove(app GrowthApp) (GrowthNextMove, bool) {
	dims := map[string]bool{}
	areas := 0
	for i, a := range app.Audit {
		if a.Status != GrowthUnknown {
			continue
		}
		areas++
		for dim := range c.cat.Areas[i].Applies {
			if app.Profile.dim(dim).Source == GrowthProfileUnknown {
				dims[dim] = true
			}
		}
	}
	if areas == 0 || len(dims) == 0 {
		return GrowthNextMove{}, false
	}
	var labels []string
	for _, dim := range growthProfileDimensions {
		if dims[dim] {
			labels = append(labels, growthDimLabel[dim])
		}
	}
	return GrowthNextMove{
		AreaIDs: []string{},
		Kind:    "set_profile",
		Title:   "Write the product profile",
		Why: fmt.Sprintf("%s cannot be judged until the product's %s are on file.",
			growthCount(float64(areas), "area", "areas"), growthAnd(labels)),
		BlockedBy: []string{}, Branch: "strategy", Skills: []string{},
		Brief: "compound product import <product.yaml> (add a profile block: " + strings.Join(labels, ", ") + ")",
	}, true
}

func (c growthCtx) openHypothesisFor(g *growthGroup, app GrowthApp, areaID string) bool {
	area, ok := c.cat.area(areaID)
	if !ok {
		return false
	}
	for _, spec := range c.forms(app.Profile, area) {
		if g.hasOpenHypothesisFor(spec) {
			return true
		}
	}
	return false
}
