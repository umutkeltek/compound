package product

import (
	"fmt"
	"strings"
)

const (
	GrowthModelOneTime      = "one_time"
	GrowthModelSubscription = "subscription"
	GrowthModelFree         = "free"
)

const (
	growthModelFromAppFunnel = "app_funnel"
	growthModelFromProfile   = "profile"
	growthModelFromSales     = "sales_report"
	growthModelNothingSold   = "nothing_sold"
	growthModelUnknown       = "unknown"
)

const growthNoTrackingNote = "Stays dark: this app promises no tracking, so it sends no in-app events."

var growthModelSteps = map[string][]string{
	GrowthModelOneTime:      {"impressions", "product_page_views", "first_time_downloads", "opened_app", "activation", "paywall_views", "purchases", "refunds"},
	GrowthModelSubscription: {"impressions", "product_page_views", "first_time_downloads", "opened_app", "activation", "paywall_views", "trials", "first_payments", "renewals"},
	GrowthModelFree:         {"impressions", "product_page_views", "first_time_downloads", "opened_app", "activation", "came_back_d7"},
}

func growthFunnelSteps(model string, returns bool) []string {
	steps := growthModelSteps[model]
	if !returns {
		return steps
	}
	var out []string
	for _, id := range steps {
		if id == "came_back_d7" {
			continue
		}
		out = append(out, id)
		if id == "activation" {
			out = append(out, "came_back")
		}
	}
	return out
}

type growthMoney struct {
	model        string
	source       string
	freeByDesign bool
}

func (c growthCtx) moneyModel(g *growthGroup, profile GrowthProfile) growthMoney {
	if a := g.funnelApp; a != nil {
		switch a.Model {
		case GrowthModelOneTime, GrowthModelSubscription:
			return growthMoney{model: a.Model, source: growthModelFromAppFunnel}
		case "mixed":
			if g.soldKinds[GrowthModelSubscription] {
				return growthMoney{model: GrowthModelSubscription, source: growthModelFromAppFunnel}
			}
			return growthMoney{model: GrowthModelOneTime, source: growthModelFromAppFunnel}
		case GrowthModelFree:
			return growthMoney{model: GrowthModelFree, source: growthModelFromAppFunnel, freeByDesign: true}
		}
	}
	if profile.RevenueModels.Source == GrowthProfileDeclared {
		models := profile.RevenueModels.Values
		switch {
		case containsString(models, GrowthModelSubscription):
			return growthMoney{model: GrowthModelSubscription, source: growthModelFromProfile}
		case containsString(models, GrowthModelOneTime):
			return growthMoney{model: GrowthModelOneTime, source: growthModelFromProfile}
		case containsString(models, "none"):
			return growthMoney{model: GrowthModelFree, source: growthModelFromProfile, freeByDesign: true}
		}
	}
	switch {
	case g.soldKinds[GrowthModelSubscription] || g.subscriptionIDs:
		return growthMoney{model: GrowthModelSubscription, source: growthModelFromSales}
	case g.soldKinds[GrowthModelOneTime]:
		return growthMoney{model: GrowthModelOneTime, source: growthModelFromSales}
	}
	iap := g.daily["app_store_connect_iap_units"]
	if len(iap) == 0 {
		return growthMoney{model: GrowthModelOneTime, source: growthModelUnknown}
	}
	for _, v := range iap {
		if v > 0 {
			return growthMoney{model: GrowthModelOneTime, source: growthModelFromSales}
		}
	}
	return growthMoney{model: GrowthModelFree, source: growthModelNothingSold}
}

type growthFunnelDef struct {
	id, label string
	storeOnly bool
	blind     string
	fetch     func() (r growthFunnelRead, label, noun, source string, ok bool)
}

func (c growthCtx) funnelDefs(g *growthGroup) map[string]growthFunnelDef {
	first := func(reads ...func() (growthFunnelRead, bool)) (growthFunnelRead, bool) {
		for _, read := range reads {
			if r, ok := read(); ok {
				return r, true
			}
		}
		return growthFunnelRead{}, false
	}
	total := func(metric string) func() (growthFunnelRead, bool) {
		return func() (growthFunnelRead, bool) { return c.funnelTotal(g, metric) }
	}
	reading := func(globs ...string) func() (growthFunnelRead, bool) {
		return func() (growthFunnelRead, bool) { return c.funnelReading(g, globs...) }
	}
	plain := func(label, noun, source string, reads ...func() (growthFunnelRead, bool)) func() (growthFunnelRead, string, string, string, bool) {
		return func() (growthFunnelRead, string, string, string, bool) {
			r, ok := first(reads...)
			return r, label, noun, source, ok
		}
	}
	events := func(step, label, noun string, fallback ...func() (growthFunnelRead, bool)) func() (growthFunnelRead, string, string, string, bool) {
		return func() (growthFunnelRead, string, string, string, bool) {
			if r, ok := c.funnelTotal(g, appFunnelMetricPrefix+step); ok {
				return r, label, noun, "Counted by app-funnel (installs that reached this step).", true
			}
			r, ok := first(fallback...)
			return r, label, noun, "", ok
		}
	}
	eventsBlind := func(light string) string {
		if g.sendsNoEvents() {
			return growthNoTrackingNote
		}
		return light
	}
	return map[string]growthFunnelDef{
		"impressions": {"impressions", "App Store impressions", true, "Lights up with Apple's App Store Discovery and Engagement report.", plain("App Store impressions", "impressions", "",
			total("app_store_connect_impressions"), reading("app_store_connect_impressions"), reading("app.impressions"))},
		"product_page_views": {"product_page_views", "Product page views", true, "Lights up with Apple's App Store Discovery and Engagement report.", plain("Product page views", "product page views", "",
			total("app_store_connect_product_page_views"), reading("app_store_connect_product_page_views"))},
		"first_time_downloads": {"first_time_downloads", "First-time downloads", true, "Lights up with the Sales report.", func() (growthFunnelRead, string, string, string, bool) {
			if r, ok := first(total(growthSalesFirstDownloads), reading(growthSalesFirstDownloads)); ok {
				return r, "New downloads", "new downloads", growthSalesDownloadsNote, true
			}
			r, ok := first(total("app_store_connect_first_time_downloads"), reading("app_store_connect_first_time_downloads"), reading("app.downloads_first_time"))
			return r, "First-time downloads", "first-time downloads", growthAnalyticsDownloadsNote, ok
		}},
		"opened_app": {"opened_app", "Opened the app", true, growthInstallsBlindNote, func() (growthFunnelRead, string, string, string, bool) {
			if r, ok := c.funnelTotal(g, appFunnelMetricPrefix+"first_open"); ok {
				return r, "Opened the app", "first opens", "Counted by app-funnel (first open of each install).", true
			}
			r, ok := c.funnelTotal(g, growthInstallsMetric)
			r.sample = true
			return r, "Opened the app", "installs", growthInstallsNote, ok
		}},
		"activation": {"activation", "Activation", false, eventsBlind("Lights up when the app sends its value moment to app-funnel."),
			events("activated", "Activation", "activations", reading("posthog_*activation*", "posthog_*onboarding*"))},
		"paywall_views": {"paywall_views", "Paywall views", true, eventsBlind("Lights up when the app sends paywall views to app-funnel."),
			events("paywall_shown", "Paywall views", "paywall views", reading("posthog_*paywall*"))},
		"purchases": {"purchases", "Purchases", false, "Lights up with the Sales report.", func() (growthFunnelRead, string, string, string, bool) {
			if len(g.mainProducts) > 0 {
				if r, ok := c.funnelTotal(g, growthMainBuyersMetric); ok {
					return r, "Purchases", "purchases", growthMainBuyersNote(g), true
				}
			}
			return plain("Purchases", "purchases", "",
				total(growthBuyersNetMetric), total("app_store_connect_iap_units"), reading("app_store_connect_iap_units"),
				total("app_store_connect_app_units"), reading("app_store_connect_app_units"))()
		}},
		"refunds": {"refunds", "Refunds", true, "Lights up with the Sales report's refund rows.", plain("Refunds", "refunds", "Counted by the Sales report (exact).", total(growthRefundsMetric))},
		"trials": {"trials", "Trials", true, "Lights up with the Sales report.", func() (growthFunnelRead, string, string, string, bool) {
			if r, ok := c.funnelTotal(g, appFunnelMetricPrefix+"trial_started"); ok {
				return r, "Trials", "trials", "Counted by app-funnel (installs that started a trial).", true
			}
			if r, ok := c.funnelTotal(g, growthSalesTrialStarts); ok {
				return r, "Free trials", "free trials", "Counted by the Sales report (exact): new plans that started with a free trial.", true
			}
			r, ok := c.funnelTotal(g, growthTrialStartsMetric)
			return r, "Trials", "trials", growthSubscriptionEventsNote, ok
		}},
		"first_payments": {"first_payments", "First payments", true, "Lights up with the Sales report.", func() (growthFunnelRead, string, string, string, bool) {
			if r, ok := c.funnelTotal(g, growthSalesPaidStarts); ok {
				return r, "First payments", "first payments", "Counted by the Sales report (exact): new paid plans.", true
			}
			r, ok := c.funnelTotal(g, growthPaidStartsMetric)
			return r, "First payments", "first payments", growthSubscriptionEventsNote, ok
		}},
		"renewals": {"renewals", "Renewals", true, "Lights up with the Sales report.", func() (growthFunnelRead, string, string, string, bool) {
			if r, ok := c.funnelTotal(g, growthSalesRenewals); ok {
				return r, "Renewals", "renewals", "Counted by the Sales report (exact).", true
			}
			if r, ok := c.funnelTotal(g, growthRenewalsMetric); ok {
				return r, "Renewals", "renewals", growthSubscriptionEventsNote, true
			}
			r, ok := first(total(appFunnelMetricPrefix+"apple_renewal"), reading("posthog_*renew*"))
			return r, "Renewals", "renewals", "", ok
		}},
		"came_back_d7": {"came_back_d7", "Came back on day 7", false, eventsBlind("Lights up with app-funnel's weekly cohorts."), func() (growthFunnelRead, string, string, string, bool) {
			r, ok := c.cohortReturns(g)
			return r, "Came back on day 7", "installs back on day 7", "Counted by app-funnel weekly cohorts whose seventh day has passed.", ok
		}},
	}
}

func growthMainBuyersNote(g *growthGroup) string {
	return "Counted by the Sales report: net buyers of " + strings.Join(growthSortedKeys(g.mainProducts), ", ") + " only; other paid products are counted apart."
}

const (
	growthInstallsMetric         = "app_store_connect_app_installs"
	growthInstallsNote           = "Installs from Apple's Installs and deletions report: only people who share data with developers, so a sample and a lower bound."
	growthInstallsBlindNote      = "Apple's Installs and deletions report has no rows for this app yet. Apple counts only people who share data with developers and leaves out small numbers. No code in the app."
	growthSubscriptionEventsNote = "Counted by Apple's Subscription event report (noised)."
)

func (c growthCtx) cohortReturns(g *growthGroup) (growthFunnelRead, bool) {
	_, from, to := c.funnelWindow()
	asOf := growthDayStr(c.opts.AsOf)
	var r growthFunnelRead
	found := false
	for _, co := range g.funnelCohorts {
		start, ok := parseGrowthDay(co.CohortWeek)
		if !ok || co.CohortWeek < from || co.CohortWeek > to || growthDayStr(start.AddDate(0, 0, 13)) > asOf {
			continue
		}
		r.v += co.RetainedD7
		if co.CohortWeek > r.date {
			r.date = co.CohortWeek
		}
		found = true
	}
	return r, found
}

func (c growthCtx) funnel(g *growthGroup, profile GrowthProfile) []GrowthFunnelStage {
	money := c.moneyModel(g, profile)
	defs := c.funnelDefs(g)
	end, from, to := c.funnelWindow()
	w := c.opts.WindowDays
	steps := growthFunnelSteps(money.model, g.reportsReturns())
	out := make([]GrowthFunnelStage, 0, len(steps))
	for _, id := range steps {
		if id == "came_back" {
			out = append(out, c.returnStage(g))
			continue
		}
		d := defs[id]
		st := GrowthFunnelStage{ID: d.id, Label: d.label}
		if d.storeOnly && !profile.isStoreApp() {
			st.Status = GrowthNotApplicable
			st.Note = "Does not apply: this product is not sold in an app store."
			out = append(out, st)
			continue
		}
		r, label, noun, source, ok := d.fetch()
		if !ok {
			st.Status = GrowthBlind
			st.Note = d.blind
			if d.id == "purchases" && (len(g.daily["app_store_connect_units"]) > 0 || len(g.ranges["app_store_connect_units"]) > 0) {
				st.Note = "Units are tracked, but purchases are not separated from free downloads."
			}
			out = append(out, st)
			continue
		}
		st.Label = label
		st.Value, st.AsOf, st.Sample = growthPtr(r.v), r.date, r.sample
		count := growthCount(r.v, strings.TrimSuffix(noun, "s"), noun)
		fresh := r.date
		if rep := g.reported[r.metric]; r.metric != "" && rep > fresh {
			fresh = rep
		}
		age := c.age(fresh)
		switch {
		case r.days > 0:
			st.WindowStart, st.WindowEnd, st.DaysReported = from, to, r.days
			if p, pd := c.sumRange(g.daily[r.metric], end+2*w-1, end+w); pd > 0 {
				st.Previous = growthPtr(p)
			}
			switch {
			case age > c.opts.StaleDays:
				st.Status = GrowthStale
				st.Note = fmt.Sprintf("%s from %s to %s, but the newest data is from %s, %s ago.", count, from, to, r.date, growthDays(c.age(r.date)))
			case r.days < w || r.sample:
				st.Status = GrowthPartial
				if r.sample {
					st.Note = fmt.Sprintf("%s from %s to %s (%d of %s reported).", count, from, to, r.days, growthDays(w))
				} else {
					st.Note = fmt.Sprintf("At least %s from %s to %s: only %d of %s have data, so the true total may be higher.", count, from, to, r.days, growthDays(w))
				}
			default:
				st.Status = GrowthMeasured
				st.Note = fmt.Sprintf("%s from %s to %s (%d of %s reported).", count, from, to, r.days, growthDays(w))
			}
		case age > c.opts.StaleDays:
			st.Status = GrowthStale
			st.Note = fmt.Sprintf("Last reading was %s on %s, %s ago.", count, r.date, growthDays(age))
		case d.id == "came_back_d7":
			st.Status = GrowthMeasured
			st.WindowStart, st.WindowEnd = from, to
			st.Note = fmt.Sprintf("%s from cohorts that started %s to %s.", count, from, to)
		default:
			st.Status = GrowthMeasured
			st.Note = fmt.Sprintf("%s, one reading on %s, not a total over %s to %s.", count, r.date, from, to)
		}
		if source != "" {
			st.Note += " " + source
		}
		out = append(out, st)
	}
	return out
}
