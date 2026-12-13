import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";

import { mapGrowthModel } from "../src/lib/growth.ts";
import { findBannedPhrases } from "../src/lib/plain-words.ts";
import { darkStepSource, mapFunnelBoard, percent, transitionWords } from "../src/lib/funnel.ts";
import {
  FULL_FUNNEL_NEEDS_NEWER_DATA,
  FoldedApps,
  FunnelCounts,
  FunnelLegend,
  LeakBoard,
  PortfolioFunnel,
  funnelAnswer,
  portfolioSteps,
  weekly,
} from "../src/components/growth/Funnel.tsx";
import { AppNumbers } from "../src/components/growth/AppNumbers.tsx";
import { AdsPayback, AppLens, ChangeList, changeText, CountryBoard, DayTimeline, HealthStrip, RatingsCard, SourceSplit, SubscriptionsCard, WebFunnel } from "../src/components/growth/FunnelLens.tsx";
import { mapFunnelLens } from "../src/lib/funnel-lens.ts";
import { FunnelFlow, appFlowColumns } from "../src/components/growth/FunnelFlow.tsx";

const text = (html) => html.replace(/<[^>]+>/g, " ").replace(/&#x27;|&apos;/g, "'").replace(/&amp;/g, "&").replace(/&quot;/g, '"').replace(/\s+/g, " ").trim();
const win = { window_start: "2030-02-12", window_end: "2030-03-13" };
const step = (id, label, value, extra = {}) => ({ id, label, value, as_of: "2030-03-13", status: value == null ? "blind" : "measured", note: value == null ? "Nothing measures this stage today." : "", ...(value == null ? {} : win), ...extra });
const funnel = (seen, page, dl, paid, paidNote) => [
  step("impressions", "App Store impressions", seen),
  step("product_page_views", "Product page views", page),
  step("first_time_downloads", "New downloads", dl),
  step("activation", "Activation", null),
  step("paywall_views", "Paywall views", null, paidNote ? { note: paidNote } : {}),
  step("purchases", "Purchases", paid),
  step("renewals", "Renewals", null),
];
const kpi = (value, unit = "count", extra = {}) => ({ value, previous: value, has_data: true, latest_date: "2030-03-13", days_reported: 30, days_in_window: 30, unit, ...win, ...extra });
const app = (id, name, f, extra = {}) => ({
  product_id: id,
  name,
  aliases: [],
  freshness: { latest_date: "2030-03-13", stale: false, sources: [{ source: "app_store_connect", latest_date: "2030-03-13", days_since: 1, stale: false }] },
  kpis: { proceeds_usd: kpi(812.4, "usd"), units: kpi(f[2].value ?? 0) },
  series: {},
  funnel: f,
  ...extra,
});
const t = (id, from, to, n_from, n_to, extra = {}) => ({
  id, from, to, rate: n_to / n_from, previous_rate: null, middle: null, n_from, n_to, judgeable: n_from >= 30 && n_to >= 3, tone: "neutral", ...extra,
});

const board = {
  ...win,
  middle: { seen_page: 0.04, page_download: 0.48, download_paid: 0.07 },
  apps: [
    {
      product_id: "product:pocket-log", name: "Pocket Log", model: "one_time",
      transitions: [
        t("seen_page", "impressions", "product_page_views", 12000, 790, { previous_rate: 0.069, middle: 0.04, tone: "good" }),
        t("page_download", "product_page_views", "first_time_downloads", 790, 450, { previous_rate: 0.5, middle: 0.48, tone: "good" }),
        t("download_paid", "first_time_downloads", "purchases", 450, 36, { previous_rate: 0.11, middle: 0.07, tone: "bad" }),
      ],
      biggest_leak: { transition_id: "download_paid", kind: "fell", sentence: "8 of every 100 downloaders paid, down from 11." },
      worth: { usd_month: 214.6, downloads_month: null, basis: "own_previous" },
    },
    {
      product_id: "product:tide-chart", name: "Tide Chart", model: "free",
      transitions: [
        t("seen_page", "impressions", "product_page_views", 1300, 150, { middle: 0.04, tone: "good" }),
        t("page_download", "product_page_views", "first_time_downloads", 150, 22, { middle: 0.48, tone: "bad" }),
      ],
      biggest_leak: { transition_id: "page_download", kind: "below_middle", sentence: "The page loses most of its visitors." },
      worth: { usd_month: null, downloads_month: 48, basis: "middle" },
    },
    {
      product_id: "product:quiet-lamp", name: "Quiet Lamp", model: "monthly",
      transitions: [
        t("seen_page", "impressions", "product_page_views", 700, 20, { middle: 0.04, tone: "bad" }),
        t("page_download", "product_page_views", "first_time_downloads", 20, 18, { middle: 0.48 }),
        t("download_paid", "first_time_downloads", "purchases", 18, 1, { middle: 0.07, comparison_note: "too few to call: 1 of 18 against 3 of 20" }),
      ],
      biggest_leak: { transition_id: "seen_page", kind: "below_middle", sentence: "Few people tap the card in search." },
      worth: { usd_month: null, downloads_month: 5, basis: "middle" },
    },
  ],
  all: {
    product_id: "", name: "All apps", model: "", app_count: 5, biggest_leak: null, worth: null,
    transitions: [
      t("seen_page", "impressions", "product_page_views", 14300, 965),
      t("page_download", "product_page_views", "first_time_downloads", 965, 492),
      t("download_paid", "first_time_downloads", "purchases", 492, 37),
    ],
  },
  too_few: ["product:small-step"],
  free_by_design: ["product:tide-chart", "product:open-meter"],
};

const apps = [
  app("product:pocket-log", "Pocket Log", funnel(12000, 790, 450, 36, "Stays dark: this app promises no tracking."), {
    kpis: { proceeds_usd: kpi(812.4, "usd"), units: kpi(450), ad_cpa_usd: kpi(1.2, "usd"), ad_conversions: kpi(98), ad_spend_usd: kpi(117.6, "usd") },
    series: { ad_spend_usd: [{ date: "2030-03-12", value: 4 }] },
  }),
  app("product:tide-chart", "Tide Chart", funnel(1300, 150, 22, null)),
  app("product:quiet-lamp", "Quiet Lamp", funnel(700, 20, 18, 1)),
  app("product:small-step", "Small Step", funnel(90, 4, 2, null)),
  app("product:open-meter", "Open Meter", funnel(800, 40, 30, null)),
];
const payload = { schema_version: "compound.product_growth.v0.2", generated_at: "2030-03-14T00:00:00Z", portfolio: { totals: { proceeds_usd: kpi(900, "usd") } }, apps };
const withBoard = mapGrowthModel({ ...payload, funnel_board: board });
const without = mapGrowthModel(payload);
const visible = [];
const seeAll = (html) => {
  const words = text(html);
  visible.push(words);
  return words;
};

{
  assert.equal(without.funnelBoard, null, "an older binary has no board");
  assert.equal(mapFunnelBoard("nope"), null);
  assert.equal(mapFunnelBoard([]), null);
  const b = withBoard.funnelBoard;
  assert.ok(b, "the board is read");
  assert.equal(b.apps.length, 3);
  assert.equal(b.all.appCount, 5);
  assert.equal(b.apps[0].transitions[2].previousRate, 0.11);
  assert.equal(b.apps[0].biggestLeak.kind, "fell");
  assert.equal(b.apps[1].worth.usdMonth, null);
  assert.equal(b.apps[1].worth.downloadsMonth, 48);
  assert.deepEqual(b.freeByDesign, ["product:tide-chart", "product:open-meter"]);
  const odd = mapFunnelBoard({ apps: [{ product_id: "product:x", transitions: [{ id: "a" }, { id: "b", from: "impressions", to: "purchases", tone: "loud" }] }] });
  assert.equal(odd.apps[0].transitions.length, 1, "a transition without both ends is dropped");
  assert.equal(odd.apps[0].transitions[0].tone, "neutral", "an unknown tone reads as neutral, never as good or bad");
  assert.equal(odd.apps[0].transitions[0].rate, null, "a missing rate stays unknown, never zero");
}

console.log("funnel cases ok: funnel_board maps, unknown stays unknown, absent board is null");

{
  const b = withBoard.funnelBoard;
  const answer = funnelAnswer(b, withBoard.apps);
  visible.push(answer);
  assert.ok(answer.startsWith("From Feb 12 to Mar 13, 14,300 people saw one of your 5 apps in the App Store."), answer);
  assert.ok(answer.includes("492 downloaded and 37 paid."), answer);
  assert.ok(answer.includes("The leak that costs the most is in Pocket Log. 8 of every 100 downloaders paid, down from 11."), answer);
  assert.ok(answer.includes("Fixing it is worth about $215 a month, at its own earlier rate."), answer);

  const flow = seeAll(renderToStaticMarkup(createElement(PortfolioFunnel, { board: b, apps: withBoard.apps })));
  for (const want of ["Saw it", "14,300", "Opened page", "965", "Downloaded", "492", "Paid", "37", "6.7% opened the page", "51.0% downloaded", "7.5% of downloaders paid"]) {
    assert.ok(flow.includes(want), `all-apps funnel shows ${want}: ${flow}`);
  }
  const steps = portfolioSteps(b.all, withBoard.apps, new Set(b.apps.map((a) => a.productId)));
  assert.deepEqual(steps.map((s) => s.name), ["Saw it", "Opened page", "Downloaded", "Got started · Reached the paywall", "Paid"], "dark steps between measured steps fold into one dashed column; none after the last measured step");
  assert.equal(steps[3].value, null, "a dark step has no number");
  const flowHtml = renderToStaticMarkup(createElement(PortfolioFunnel, { board: b, apps: withBoard.apps }));
  assert.ok(flowHtml.includes("border-dashed") && flowHtml.includes("data-dark-step"), "the dark step is drawn dashed");
  assert.ok(flow.includes("Not counted 1 app keeps this private"), `the dark step says how many apps keep it private: ${flow}`);
  assert.ok(flow.includes("−13,335 left here") && flow.includes("−455 left somewhere in here"), "the flow says how many people left at each step, and when the step is not known");
  assert.ok(flowHtml.includes("data-flow-table") && flow.includes("Only a count inside an app lights these steps."), "the numbers table says why a step is dark");

  const boardHtml = renderToStaticMarkup(createElement(LeakBoard, { board: b, apps: withBoard.apps }));
  assert.ok(boardHtml.includes("too few to call: 1 of 18 against 3 of 20"));
  const words = seeAll(boardHtml);
  assert.ok(words.indexOf("Pocket Log") < words.indexOf("Tide Chart") && words.indexOf("Tide Chart") < words.indexOf("Quiet Lamp"), "apps keep the board's ranking");
  for (const want of ["One-time purchase", "Monthly plan", "Buying fell", "Store page", "Store card", "≈ $215", "+48", "downloads a month", "was 11.0%", "no paid step", "too few to judge"]) {
    assert.ok(words.includes(want), `leak board shows ${want}`);
  }
  assert.ok(boardHtml.includes("text-crit") && boardHtml.includes("text-good"), "the leak is red and above-middle steps are green");
  assert.ok(!/\b0\.0%/.test(words), "no step reads as zero");
  assert.ok(!/product:|seen_page|page_download|download_paid|one_time|below_middle/.test(words), `no internal ids in the board: ${words}`);

  const legend = seeAll(renderToStaticMarkup(createElement(FunnelLegend)));
  assert.ok(legend.includes("above your apps' middle") && legend.includes("not measured yet"), legend);
  const folded = seeAll(renderToStaticMarkup(createElement(FoldedApps, { board: b, apps: withBoard.apps })));
  assert.equal(folded.replace(/\b[A-Z] (?=[A-Z][a-z])/g, ""), "Too few visits to judge yet: Small Step Their first job is getting seen. Free by design: Open Meter Its funnel ends at the download.", "too few and free by design fold into two rows of app chips; an app on the board is not repeated");
  assert.ok(!folded.includes("Tide Chart"), "an app on the board is not repeated among the folded apps");
}

console.log("funnel cases ok: the tab answers in one sentence, draws all apps and ranks the leaks from the board");

{
  const app = withBoard.apps[0];
  const html = renderToStaticMarkup(createElement(AppNumbers, { app, board: withBoard.funnelBoard }));
  const words = seeAll(html);
  assert.ok(words.includes("Pocket Log, step by step"), words);
  assert.ok(words.includes("Feb 12 – Mar 13, compared with the 30 days before."), "the funnel names its days");
  assert.ok(words.includes("6.6% of viewers opened the page 6.9% 4.0%"), `the numbers table shows the share, the 30 days before and your apps' middle: ${words}`);
  assert.ok(words.includes("↓ 8.0% of downloaders paid"), "the leaking step is marked down");
  assert.ok(html.includes("data-step-by-step") && !html.includes("data-funnel-period"), "the step-by-step funnel replaces the old strip");
  assert.ok(words.includes("Got started · Reached the paywall — Only a count inside the app would light this. Stays dark: this app promises no tracking."), "neighbouring dark steps fold into one, keeping each note");
  assert.ok(words.includes("Kept private This app promises to collect nothing"), "a dark step kept dark by promise says so");
  assert.ok(words.includes("Renewed Not counted") && html.includes("data-dark-step"), "a dark step not kept by promise reads not counted");
  assert.ok(words.includes("Only a count inside the app would light this."), "a dark step names what would light it");
  assert.ok(words.includes("Stays dark: this app promises no tracking."), "a specific note from the data is shown as written");
  assert.ok(words.includes("Apple's subscription event report would light this."), words);
  assert.ok(!/Got started \d|Reached the paywall \d|Renewed \d/.test(words), "a dark step never shows a number");
  assert.ok(words.includes("Biggest drop") && words.includes("Buying fell") && words.includes("11.0%") && words.includes("36 of 450"), words);
  assert.ok(words.includes("Fixing it is worth about $215 a month, at its own earlier rate."), words);
  assert.ok(words.includes("Ads next to sales") && words.includes("Cost per install") && words.includes("from 450 new downloads"), "the ads card shows when ads and sales both have numbers");
  assert.ok(!html.includes("data-volume-card"), "the views-and-downloads card stays hidden without a daily views series");

  const free = renderToStaticMarkup(createElement(AppNumbers, { app: withBoard.apps[3], board: withBoard.funnelBoard }));
  const freeWords = seeAll(free);
  assert.ok(freeWords.includes("Too few visits to judge the share between steps yet."), freeWords);
  assert.ok(!free.includes("data-biggest-drop") && !free.includes("data-ads-sales-card"), "no leak card and no ads card without the data");

  assert.equal(darkStepSource({ id: "activation", note: "Nothing measures this stage today." }), "Only a count inside the app would light this.");
  assert.equal(darkStepSource({ id: "mystery_step", note: "" }), "Nothing measures this step yet.");
  assert.equal(percent(null), "—");
  assert.equal(transitionWords({ from: "first_time_downloads", to: "purchases", rate: 0.083 }), "8.3% of downloaders paid");

  const daily = Array.from({ length: 70 }, (_, i) => ({ date: new Date(Date.UTC(2030, 0, 3 + i)).toISOString().slice(0, 10), value: i === 20 ? null : 10 }));
  const weeks = weekly(daily, "2030-03-13", 10);
  assert.equal(weeks.length, 10);
  assert.equal(weeks[9].value, 70);
  assert.equal(weekly([], "2030-03-13", 3).every((w) => w.value === null), true, "a week with no data is a gap, never zero");
  const volumeApp = mapGrowthModel({ ...payload, apps: [{ ...apps[0], series: { impressions: daily.map((p) => ({ ...p, value: 100 })), units: daily } }], funnel_board: board }).apps[0];
  const volume = seeAll(renderToStaticMarkup(createElement(AppNumbers, { app: volumeApp, board: withBoard.funnelBoard })));
  assert.ok(volume.includes("Views and downloads, week by week") && volume.includes("Store views went from 700 to 700 a week"), volume);
}

console.log("funnel cases ok: the app page shows each step, the share moving on, dashed dark steps and the biggest drop");

{
  const html = renderToStaticMarkup(createElement(AppNumbers, { app: without.apps[0], board: without.funnelBoard }));
  const words = seeAll(html);
  assert.ok(words.includes(FULL_FUNNEL_NEEDS_NEWER_DATA), words);
  assert.ok(html.includes("data-funnel-fallback") && !html.includes("data-step-by-step"), "the old funnel strip stays");
  assert.ok(words.includes("12,000") && words.includes("450"), "today's counts still show");
  const counts = renderToStaticMarkup(createElement(FunnelCounts, { apps: without.apps }));
  const countWords = seeAll(counts);
  assert.ok(countWords.includes("Pocket Log") && countWords.includes("Saw it") && countWords.includes("12,000"), countWords);
  assert.ok(counts.includes("data-dark-step") && !/>0</.test(counts), "blind steps are dashed, never 0");
  const noAll = { ...withBoard.funnelBoard, all: null };
  const noAllWords = seeAll(renderToStaticMarkup(createElement(PortfolioFunnel, { board: noAll, apps: withBoard.apps })));
  assert.ok(noAllWords.includes("The all-apps funnel needs the newer growth data."), noAllWords);
  const noAllAnswer = funnelAnswer(noAll, withBoard.apps);
  assert.ok(noAllAnswer.startsWith("The leak that costs the most is in Pocket Log."), noAllAnswer);
}

console.log("funnel cases ok: without funnel_board the page keeps today's funnel and says the full one needs newer data");

{
  const plan = {
    product_id: "product:plan-box", name: "Plan Box", model: "subscription",
    transitions: [
      t("seen_page", "impressions", "product_page_views", 900, 40, { middle: 0.04 }),
      t("page_download", "product_page_views", "first_time_downloads", 40, 30, { middle: 0.48 }),
      t("download_first", "first_time_downloads", "first_payments", 30, 3, { middle: 0.1 }),
    ],
    biggest_leak: null, worth: null,
  };
  const planBoard = mapFunnelBoard({ ...board, apps: [...board.apps, plan] });
  const promise = "Stays dark: this app promises no tracking, so it sends no in-app events.";
  const planFunnel = [
    step("impressions", "App Store impressions", 900),
    step("product_page_views", "Product page views", 40),
    step("first_time_downloads", "New downloads", 30),
    step("opened_app", "Opened the app", null, { note: "Apple's Installs and deletions report has no rows for this app yet." }),
    step("activation", "Activation", null, { note: promise }),
    step("paywall_views", "Paywall views", null, { note: promise }),
    step("trials", "Free trials", 4),
    step("first_payments", "First payments", 3),
    step("renewals", "Renewals", 2),
  ];
  const planApp = app("product:plan-box", "Plan Box", planFunnel);
  const boardWords = seeAll(renderToStaticMarkup(createElement(LeakBoard, { board: planBoard, apps: [...withBoard.apps, planApp] })));
  assert.ok(boardWords.includes("Paid share of downloaders") && !boardWords.includes("First payment share of downloaders"), `a first payment shares the one Paid column: ${boardWords}`);
  assert.ok(boardWords.includes("10.0%") && boardWords.includes("3 of 30"), "the plan's first payments read as its paid step");
  const cols = appFlowColumns(mapGrowthModel({ ...payload, apps: [planApp] }).apps[0].funnel, planBoard.apps.find((a) => a.productId === "product:plan-box"));
  assert.deepEqual(cols.map((c) => c.key), ["seen", "page", "download", "opened+activated+paywall", "first_payment"], "free trials and renewals are not drawn as steps people pass through");
  const flow = seeAll(renderToStaticMarkup(createElement(FunnelFlow, { id: "flow-plan", cols })));
  assert.ok(flow.includes("4 free trials · 2 renewals"), `the payment step lists its free trials and renewals: ${flow}`);
  assert.ok(flow.includes("Free trials started 4") && flow.includes("Renewed 2"), "the numbers table lists them as their own rows");
  assert.ok(flow.includes("Kept private") && flow.includes("Apple's Installs and deletions report has no rows for this app yet."), "the folded dark step keeps Apple's reason next to the promise");
}

console.log("funnel cases ok: a monthly plan's first payments share the Paid column; trials and renewals sit under it");

{
  const days = [];
  for (let i = 0; i < 120; i++) {
    const d = new Date(Date.UTC(2029, 10, 14) + i * 86_400_000).toISOString().slice(0, 10);
    days.push({ date: d, impressions: 300 + (i % 7) * 20, page_views: 25, downloads: i > 112 ? 1 : 14 + (i % 5), paid: i % 3 === 0 ? 2 : 1 });
  }
  const span = (start, end, d, events) => ({ start, end, days: d, events, per_day: events / d });
  const raw = {
    window_start: "2030-02-12", window_end: "2030-03-13",
    sources: { days_reported: 30, rows: [{ id: "search", impressions: 9000, gets: 300, downloads: 270 }, { id: "other", impressions: 3000, gets: 200, downloads: 180 }] },
    countries: {
      rows: ["US", "DE", "GB", "CA", "FR", "JP", "BR", "IT", "ES", "NL"].map((c, i) => ({ country: c, downloads: 200 - i * 18, paid: Math.max(0, 20 - i * 2), proceeds_usd: Math.max(0, 400 - i * 40) })),
      total: { downloads: 1190, paid: 110, proceeds_usd: 2200 },
    },
    changes: [
      { product_id: "product:pocket-log", date: "2030-03-08", kind: "store_page", label: "New screenshots", detail: "", source: "change_log", metric: "downloads", settle_days: 2, window_days: 14, before: span("2030-02-22", "2030-03-07", 14, 200), after: span("2030-03-10", "2030-03-13", 4, 30), paid_per_100_before: null, paid_per_100_after: null, p_value: null, verdict: "too_early", ready_on: "2030-03-16", overlaps: [], sentence: "New screenshots (Mar 8): only 4 days after so far." },
      { product_id: "product:pocket-log", date: "2030-03-01", kind: "version", label: "2.4.0", detail: "", source: "sales_report", metric: "paid", settle_days: 2, window_days: 14, before: span("2030-02-15", "2030-02-28", 14, 30), after: span("2030-03-03", "2030-03-13", 11, 35), paid_per_100_before: 8.1, paid_per_100_after: 10.2, p_value: 0.03, verdict: "up", ready_on: "", overlaps: [], sentence: "Version 2.4.0 (Mar 1): 3.2 paid a day in the 11 days after, 2.1 in the 14 days before." },
      { product_id: "product:quiet-lamp", date: "2030-02-20", kind: "price", label: "$24.99", detail: "from $19.99", source: "sales_report", metric: "paid", settle_days: 0, window_days: 14, before: span("2030-02-06", "2030-02-19", 14, 6), after: span("2030-02-20", "2030-03-05", 14, 5), paid_per_100_before: 9, paid_per_100_after: 7, p_value: 1, verdict: "confounded", ready_on: "", overlaps: ["1.2.0"], sentence: "Price $24.99 (Feb 20): mixed with version 1.2.0." },
      { product_id: "product:quiet-lamp", date: "2030-02-18", kind: "weird", label: "x", verdict: "nonsense" },
      { product_id: "product:quiet-lamp", date: "2029-09-01", kind: "store_card", label: "Old icon", verdict: "no_detectable_change", sentence: "Old icon (Sep 1): no clear change." },
    ],
    alerts: [{ product_id: "product:pocket-log", kind: "downloads_fell", severity: "high", date: "2030-03-13", observed: 9, expected: 42.5, p_value: 0.0001, sentence: "Downloads fell: 9 in the 7 days to Mar 13, against about 43 expected from the 4 weeks before." }],
    checks: [{ id: "downloads", ran: true }, { id: "paid", ran: true }, { id: "refunds", ran: true }, { id: "views", ran: false, why_not: "fewer than 21 days of history" }, { id: "stopped", ran: true }],
    daily: days,
  };
  const readable = "A two-week reading can show downloads only if they rise 20% or fall 18%, and sales only if they rise 80% or fall 60%.";
  const lens = mapFunnelLens({ ...raw, readable: { window_start: "2030-02-10", window_end: "2030-03-09", sentence: readable } });
  const panel = text(renderToStaticMarkup(createElement(AppLens, { app: withBoard.apps[0], lens })));
  assert.ok(panel.includes("What changed, and what could be read"));
  assert.ok(panel.includes(readable));
  assert.ok(panel.includes("listing, web-page and social lines are not read"));
  assert.equal(mapFunnelLens(raw).readable, "", "a lens with no readable part shows no sentence");
  assert.equal(mapFunnelLens(null), null, "no lens stays null");
  assert.equal(lens.changes.length, 5);
  assert.equal(lens.changes[3].verdict, "too_few_events", "an unknown verdict never reads as a result");
  assert.equal(lens.sources.rows[1].downloads, 180);
  assert.equal(mapFunnelLens({ countries: { rows: [{ country: "US" }] } }).countries.rows[0].paid, null, "a missing count stays unknown, never zero");

  const alerts = seeAll(renderToStaticMarkup(createElement(HealthStrip, { lens, apps: withBoard.apps })));
  for (const want of ["Pocket Log", "Downloads fell", "needs a look today", "9 in the 7 days to Mar 13", "about 43"]) assert.ok(alerts.includes(want), `the alert shows ${want}: ${alerts}`);
  const clear = seeAll(renderToStaticMarkup(createElement(HealthStrip, { lens: { ...lens, alerts: [] }, apps: withBoard.apps })));
  assert.ok(clear.includes("Nothing broke in the 7 days to Mar 13."), clear);
  assert.ok(clear.includes("Checked downloads, payments, refunds and downloads stopping against the 4 weeks before"), clear);
  assert.ok(clear.includes("Not checked yet: store views (fewer than 21 days of history)."), "a check that did not run says so; nothing claims a clean bill it did not check");
  const unchecked = seeAll(renderToStaticMarkup(createElement(HealthStrip, { lens: { ...lens, alerts: [], checks: lens.checks.map((c) => ({ ...c, ran: false })) }, apps: withBoard.apps, appScope: true })));
  assert.ok(unchecked.includes("Too little history to check this app") && !unchecked.includes("Nothing broke"), unchecked);

  const timelineHtml = renderToStaticMarkup(createElement(DayTimeline, { daily: lens.daily, changes: lens.changes, apps: withBoard.apps, showApp: true }));
  const timeline = seeAll(timelineHtml);
  for (const want of ["Saw it", "Downloaded", "Paid", "New versions", "1 in these days", "New screenshots", "Dec", "Jan", "Feb", "Mar"]) assert.ok(timeline.includes(want), `the timeline shows ${want}`);
  assert.ok(timelineHtml.includes("data-version-ticks") && timelineHtml.includes("Pocket Log version 2.4.0, Mar 1: Up"), "a release is a tick that names itself");
  assert.equal((timelineHtml.match(/border-l border-dashed/g) ?? []).length, 9, "each of the three non-release changes draws a dashed line through all three steps; the release does not");
  assert.ok(timeline.includes("$24.99") && !timeline.includes("Old icon"), "a change inside the days is drawn; one dated before them is not");

  const changes = seeAll(renderToStaticMarkup(createElement(ChangeList, { changes: lens.changes, apps: withBoard.apps, showApp: true })));
  for (const want of ["Mar 1", "New version", "2.4.0", "Up", "14 days before", "11 days after", "paid a day", "paid per 100 downloads 8.1 → 10", "Waiting to be judged (1)", "the first can be read on Mar 16", "Mixed with 1.2.0", "Price", "from $19.99", "Too few to tell"]) {
    assert.ok(changes.includes(want), `the change list shows ${want}: ${changes}`);
  }
  assert.ok(changes.startsWith("5 changes in these days: 1 went up, 1 made no clear change, 1 overlapped another change, 1 is too recent and 1 had too few people to tell."), changes);
  const v = (date, label, verdict) => ({ ...raw.changes[1], date, label, verdict, overlaps: [] });
  const bunch = mapFunnelLens({ changes: [v("2030-03-09", "2.4.3", "too_early"), v("2030-03-06", "2.4.2", "confounded"), raw.changes[0], v("2030-03-03", "2.4.1", "confounded"), v("2030-03-01", "2.4.0", "confounded")] }).changes;
  const bunchHtml = renderToStaticMarkup(createElement(ChangeList, { changes: bunch, apps: withBoard.apps, showApp: true }));
  const bunchWords = seeAll(bunchHtml);
  assert.equal((bunchHtml.match(/data-version-run/g) ?? []).length, 1, "close releases of one app fold into one row");
  for (const want of ["Mar 1 – Mar 9", "4 versions", "2.4.0 to 2.4.3", "Too close together", "1 is also too recent", "leave 2 weeks before the next one", "New screenshots"]) assert.ok(bunchWords.includes(want), `the folded row shows ${want}: ${bunchWords}`);
  assert.ok(bunchWords.indexOf("4 versions") < bunchWords.indexOf("New screenshots"), "the folded row sits where its newest release was");
  const cut = changeText({ label: "Lamp Pro on sale in 9...", detail: "price try try_g_20300301_lamp: Lamp Pro on sale in 9 countries", sentence: "Price Lamp Pro (Mar 1): 1.0 paid a day. Other changes came in the same weeks (1.0.5, New icon), so this one cannot be read on its own." });
  assert.equal(cut.title, "Lamp Pro on sale in 9 countries", "a label cut short reads as its whole detail, once");
  assert.equal(cut.more, "", "the detail is not repeated under the title");
  assert.ok(!/try_/.test(cut.title + cut.said), "no try codes in the words");
  assert.equal(cut.others, "1.0.5, New icon", "the overlapping changes fold out of the sentence");
  assert.ok(cut.said.endsWith("Other changes came in the same weeks, so this one cannot be read on its own."), cut.said);
  const noChanges = seeAll(renderToStaticMarkup(createElement(ChangeList, { changes: [], apps: withBoard.apps })));
  assert.ok(noChanges.includes("No changes in these days."), noChanges);

  const split = seeAll(renderToStaticMarkup(createElement(SourceSplit, { sources: lens.sources, adsInstalls: 126 })));
  for (const want of ["App Store search", "Everywhere else", "9,000 · 75%", "3.0% downloaded", "6.0% downloaded", "60% of downloads", "Apple Ads reported 126 installs"]) assert.ok(split.includes(want), `the source split shows ${want}: ${split}`);

  const countries = seeAll(renderToStaticMarkup(createElement(CountryBoard, { countries: lens.countries })));
  for (const want of ["United States", "Germany", "Japan", "2 other countries", "All countries: 1,190 new downloads, 110 paid, $2,200 proceeds", "per 100"]) assert.ok(countries.includes(want), `the country board shows ${want}: ${countries}`);
  assert.ok(!countries.includes("Netherlands"), "countries past the limit fold into one row");

  const more = mapFunnelLens({
    ...raw,
    runs: [{ product_id: "product:pocket-log", first_date: "2030-03-01", last_date: "2030-03-09", versions: 4, first_label: "2.4.0", last_label: "2.4.3", still_going: true, metric: "paid", window_days: 28, before: span("2030-02-01", "2030-02-28", 28, 40), after: span("2030-02-14", "2030-03-13", 28, 62), paid_per_100_before: 8, paid_per_100_after: 11, p_value: 0.04, verdict: "up", also_inside: ["New screenshots"], sentence: "4 releases from Mar 1 to Mar 9, taken together: 2.2 paid a day in the last 28 days, 1.4 in the 28 days before the first one. Up." }, { product_id: "product:pocket-log", first_date: "2030-03-01", last_date: "", verdict: "up" }],
    ads: {
      window_start: "2030-02-12", window_end: "2030-03-13",
      rows: [
        { product_id: "product:pocket-log", campaign: "Pocket Log US — Search Results", country: "US", spend_usd: 120, installs: 100, taps: 140, impressions: 3000, country_downloads: 200, country_paid: 20, country_proceeds_usd: 400, paid_per_100_downloads: 10, est_paid_from_ads: 10, est_proceeds_usd: 200, return_per_dollar: 1.67, why_not: "" },
        { product_id: "product:pocket-log", campaign: "Pocket Log DE — Search Results", country: "DE", spend_usd: 30, installs: 20, taps: 30, impressions: 600, country_downloads: 25, country_paid: 1, country_proceeds_usd: 15, paid_per_100_downloads: 4, est_paid_from_ads: null, est_proceeds_usd: null, return_per_dollar: null, why_not: "fewer than 30 new downloads in DE" },
      ],
      total: { spend_usd: 150, installs: 120, est_proceeds_usd: 200, return_per_dollar: 1.67 },
    },
    ratings: { date: "2030-03-13", since: "2030-03-01", count: 40, average: 4.6, by_country: [{ country: "US", count: 30, average: 4.8 }, { country: "DE", count: 6, average: 4.0 }], daily: Array.from({ length: 13 }, (_, i) => ({ date: `2030-03-${String(i + 1).padStart(2, "0")}`, count: 30 + i, average: 4.6 })) },
  });
  assert.equal(more.runs.length, 1, "a run without both dates is dropped");
  const bunchChanges = [{ ...lens.changes[1], date: "2030-03-09", label: "2.4.3", verdict: "too_early" }, { ...lens.changes[1], date: "2030-03-06", label: "2.4.2", verdict: "confounded" }, { ...lens.changes[1], date: "2030-03-03", label: "2.4.1", verdict: "confounded" }, { ...lens.changes[1], verdict: "confounded" }];
  const judged = seeAll(renderToStaticMarkup(createElement(ChangeList, { changes: bunchChanges, runs: more.runs, apps: withBoard.apps, showApp: true })));
  for (const want of ["4 versions", "So they are judged together:", "taken together: 2.2 paid a day", "Together: Up", "28 days before the first", "last 28 days", "Also in these weeks: New screenshots"]) assert.ok(judged.includes(want), `the folded releases show their joint verdict: ${want}: ${judged}`);
  const unjudged = seeAll(renderToStaticMarkup(createElement(ChangeList, { changes: bunchChanges, apps: withBoard.apps })));
  assert.ok(unjudged.includes("Too close together") && !unjudged.includes("Together:"), "without a run readout the row says only that they came too close");
  const banded = renderToStaticMarkup(createElement(DayTimeline, { daily: lens.daily, changes: lens.changes, apps: withBoard.apps, runs: more.runs }));
  assert.ok(banded.includes("4 releases Mar 1 – Mar 9, judged together: Up"), "the release row shades the run and names its verdict");

  const adsWords = seeAll(renderToStaticMarkup(createElement(AdsPayback, { ads: more.ads, apps: withBoard.apps, showApp: true })));
  for (const want of ["$1.67", "back for each $1 of ads", "$150", "120 installs", "$200", "United States", "100 installs · $1.20 each", "10 paid per 100 downloads here", "Germany", "fewer than 30 new downloads in Germany", "pay as often, and as much"]) assert.ok(adsWords.includes(want), `the ads panel shows ${want}: ${adsWords}`);

  const ratingWords = seeAll(renderToStaticMarkup(createElement(RatingsCard, { ratings: more.ratings })));
  for (const want of ["4.6", "from 40 ratings on Mar 13", "+7 this week", "United States", "4.8", "(30)", "Collected every day since Mar 1", "from Mar 29"]) assert.ok(ratingWords.includes(want), `the ratings card shows ${want}: ${ratingWords}`);
  const ratedCountries = seeAll(renderToStaticMarkup(createElement(CountryBoard, { countries: lens.countries, ratings: more.ratings })));
  assert.ok(ratedCountries.includes("United States ★ 4.8 (30)") && ratedCountries.includes("★ is the store rating"), ratedCountries);
  assert.ok(ratingWords.includes("that change is judged on that country") && !ratingWords.includes("becomes readable once"), "the ratings card points to the rating changes it now judges");

  const v3 = mapFunnelLens({
    ...raw,
    sources: { days_reported: 30, rows: [
      { id: "search", impressions: 9000, page_views: 400, gets: 300, downloads: 270 },
      { id: "browse", impressions: 2000, page_views: 150, gets: 80, downloads: 90 },
      { id: "web", impressions: 300, page_views: 120, gets: 50, downloads: 45 },
      { id: "apps", impressions: 40, page_views: 10, gets: 3, downloads: 2 },
      { id: "other", impressions: 600, page_views: 30, gets: 20, downloads: 33 },
    ] },
    web: { window_start: "2030-02-12", window_end: "2030-03-13", sites: ["example.org"], google_impressions: 20000, google_clicks: 600, site_visits: 900, store_page_views_from_web: 120, downloads_from_web: 45, days_reported: 30, note: "" },
    subscriptions: { date: "2030-03-12", paying: 12, trials: 3, daily: [{ date: "2030-03-10", paying: 10, trials: 2 }, { date: "2030-03-11", paying: 11, trials: 3 }, { date: "2030-03-12", paying: 12, trials: 3 }], events: null, events_why_not: "Apple's subscription event report has no rows for these days yet." },
    changes: [{ product_id: "product:pocket-log", date: "2030-03-05", kind: "rating", country: "US", label: "4.7 ★ in US", detail: "from 4.6", source: "ratings", metric: "downloads", settle_days: 0, window_days: 14, before: span("2030-02-19", "2030-03-04", 14, 100), after: span("2030-03-05", "2030-03-13", 9, 80), p_value: 0.2, verdict: "no_detectable_change", ready_on: "", overlaps: [], sentence: "Rating 4.7 ★ in US, from 4.6 (Mar 5): 8.9 downloads a day in the 9 days after in US, 7.1 before. No clear change yet." }],
  });
  assert.equal(v3.sources.rows[2].pageViews, 120);
  assert.equal(v3.changes[0].country, "US");
  const split5Html = renderToStaticMarkup(createElement(SourceSplit, { sources: v3.sources }));
  const split5 = seeAll(split5Html);
  for (const want of ["App Store search", "Browsing the App Store", "Websites", "Other apps", "Not known", "Opened the store page", "App Store search 400 56% 270 61% 68%", "App Store search: 68% downloaded", "Websites: 38% downloaded", "Other apps 10 1.4% 2 0.5% 20%", "The App Store also showed the app 9,000 times in search and 2,000 times in browsing"]) assert.ok(split5.includes(want), `the full split shows ${want}: ${split5}`);
  assert.ok(!split5.includes("Everywhere else"), "with the full split, the rest is 'not known', not 'everywhere else'");
  assert.ok(split5Html.includes("var(--viz-4)") && split5Html.includes("var(--viz-3)"), "each source has its own chart colour");
  assert.ok(!split5.includes("Other apps: 20% downloaded"), "a source too thin for a pill gets no pill; its rate is in the table");
  assert.ok(split5.includes("Not known 30 4.2% 33 7.5% —"), "more downloads than page visits shows no rate rather than one above 100%");
  assert.ok(split5Html.includes('data-source-split="full"'), "five sources use the table layout");

  const webWords = seeAll(renderToStaticMarkup(createElement(WebFunnel, { web: v3.web })));
  for (const want of ["On Google and example.org", "20,000", "Saw it in Google results", "3.0%", "600", "Clicked through to example.org", "900", "Visits to the site", "In the App Store, coming from any website", "120", "38%", "45", "not only yours"]) assert.ok(webWords.includes(want), `the web funnel shows ${want}: ${webWords}`);
  const noWeb = seeAll(renderToStaticMarkup(createElement(WebFunnel, { web: { ...v3.web, google_impressions: null, googleImpressions: null, googleClicks: null, siteVisits: null, storePageViewsFromWeb: null, downloadsFromWeb: null, note: "No site found for this app." } })));
  assert.ok(noWeb.includes("No site found for this app."), noWeb);

  const subsWords = seeAll(renderToStaticMarkup(createElement(SubscriptionsCard, { subs: v3.subscriptions })));
  for (const want of ["12", "paying now", "3", "on a free trial", "Apple's count on Mar 12", "Mar 10", "free trial", "has no rows for these days yet"]) assert.ok(subsWords.includes(want), `the monthly plans card shows ${want}: ${subsWords}`);
  const withEvents = seeAll(renderToStaticMarkup(createElement(SubscriptionsCard, { subs: { ...v3.subscriptions, events: { windowStart: "2030-02-12", windowEnd: "2030-03-13", trialStarts: 9, trialConverted: 4, paidStarts: 2, renewals: 20, cancels: 3, refunds: 1, cameBack: 0 } } })));
  for (const want of ["Feb 12 – Mar 13", "Trial turned paid 4", "Cancelled 3", "Came back 0"]) assert.ok(withEvents.includes(want), `the events show ${want}: ${withEvents}`);

  const ratingChange = seeAll(renderToStaticMarkup(createElement(ChangeList, { changes: v3.changes, apps: withBoard.apps })));
  assert.ok(ratingChange.includes("Rating") && ratingChange.includes("4.7 ★ in US") && ratingChange.includes("from 4.6") && ratingChange.includes("No clear change"), ratingChange);
}

console.log("funnel cases ok: alerts, the daily timeline, change readings, where people come from and countries");

{
  const all = visible.join(" \n ");
  assert.deepEqual(findBannedPhrases(all), [], "no banned phrase on the funnel views");
  assert.ok(!/\bCPA\b|conversion rate|cohort|transition/i.test(all), "no internal or analyst words");
}

console.log("funnel cases ok: no banned phrases, no internal words");
