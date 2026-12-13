export type LensSourceRow = { id: string; impressions: number | null; pageViews: number | null; gets: number | null; downloads: number | null };
export type LensSources = { daysReported: number | null; rows: LensSourceRow[] };
export type LensCountry = { country: string; downloads: number | null; paid: number | null; proceedsUsd: number | null };
export type LensCountries = { rows: LensCountry[]; total: { downloads: number | null; paid: number | null; proceedsUsd: number | null } };
export type LensSpan = { start: string; end: string; days: number | null; events: number | null; perDay: number | null };
export type LensVerdict = "up" | "down" | "no_detectable_change" | "too_few_events" | "too_early" | "confounded";
export type LensChange = {
  productId: string;
  date: string;
  kind: string;
  label: string;
  detail: string;
  source: string;
  metric: "downloads" | "paid";
  settleDays: number | null;
  windowDays: number | null;
  before: LensSpan | null;
  after: LensSpan | null;
  paidPer100Before: number | null;
  paidPer100After: number | null;
  pValue: number | null;
  verdict: LensVerdict;
  readyOn: string;
  overlaps: string[];
  country: string;
  sentence: string;
};
export type LensAlert = {
  productId: string;
  kind: string;
  severity: "high" | "watch";
  date: string;
  observed: number | null;
  expected: number | null;
  pValue: number | null;
  sentence: string;
};
export type LensCheck = { id: string; ran: boolean; whyNot: string };
export type LensDay = { date: string; impressions: number | null; pageViews: number | null; downloads: number | null; paid: number | null };
export type LensRun = {
  productId: string;
  firstDate: string;
  lastDate: string;
  versions: number | null;
  firstLabel: string;
  lastLabel: string;
  stillGoing: boolean;
  metric: "downloads" | "paid";
  windowDays: number | null;
  before: LensSpan | null;
  after: LensSpan | null;
  paidPer100Before: number | null;
  paidPer100After: number | null;
  pValue: number | null;
  verdict: LensVerdict;
  alsoInside: string[];
  sentence: string;
};
export type LensAdRow = {
  productId: string;
  campaign: string;
  country: string;
  spendUsd: number | null;
  installs: number | null;
  taps: number | null;
  impressions: number | null;
  countryDownloads: number | null;
  countryPaid: number | null;
  countryProceedsUsd: number | null;
  paidPer100Downloads: number | null;
  estPaidFromAds: number | null;
  estProceedsUsd: number | null;
  returnPerDollar: number | null;
  whyNot: string;
};
export type LensAds = {
  windowStart: string;
  windowEnd: string;
  rows: LensAdRow[];
  total: { spendUsd: number | null; installs: number | null; estProceedsUsd: number | null; returnPerDollar: number | null };
};
export type LensRatings = {
  date: string;
  since: string;
  count: number | null;
  average: number | null;
  byCountry: { country: string; count: number | null; average: number | null }[];
  daily: { date: string; count: number | null; average: number | null }[];
};
export type FunnelLens = {
  readable: string;
  windowStart: string;
  windowEnd: string;
  sources: LensSources | null;
  countries: LensCountries | null;
  changes: LensChange[];
  alerts: LensAlert[];
  checks: LensCheck[];
  daily: LensDay[];
  runs: LensRun[];
  ads: LensAds | null;
  ratings: LensRatings | null;
  web: LensWeb | null;
  subscriptions: LensSubscriptions | null;
};

export type LensWeb = {
  windowStart: string;
  windowEnd: string;
  sites: string[];
  googleImpressions: number | null;
  googleClicks: number | null;
  siteVisits: number | null;
  storePageViewsFromWeb: number | null;
  downloadsFromWeb: number | null;
  daysReported: number | null;
  note: string;
};

export type LensSubscriptions = {
  date: string;
  paying: number | null;
  trials: number | null;
  daily: { date: string; paying: number | null; trials: number | null }[];
  events: {
    windowStart: string;
    windowEnd: string;
    trialStarts: number | null;
    trialConverted: number | null;
    paidStarts: number | null;
    renewals: number | null;
    cancels: number | null;
    refunds: number | null;
    cameBack: number | null;
  } | null;
  eventsWhyNot: string;
};

type Raw = Record<string, unknown>;
const rec = (v: unknown): Raw => (v && typeof v === "object" && !Array.isArray(v) ? (v as Raw) : {});
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const str = (v: unknown): string => (typeof v === "string" ? v : "");
const num = (v: unknown): number | null => (typeof v === "number" && Number.isFinite(v) ? v : null);
const isObj = (v: unknown): boolean => !!v && typeof v === "object" && !Array.isArray(v);

const VERDICTS = new Set<LensVerdict>(["up", "down", "no_detectable_change", "too_few_events", "too_early", "confounded"]);

function mapSpan(v: unknown): LensSpan | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  return { start: str(o.start), end: str(o.end), days: num(o.days), events: num(o.events), perDay: num(o.per_day) };
}

function mapChange(v: unknown): LensChange {
  const o = rec(v);
  const verdict = str(o.verdict) as LensVerdict;
  return {
    productId: str(o.product_id),
    date: str(o.date),
    kind: str(o.kind),
    label: str(o.label),
    detail: str(o.detail),
    source: str(o.source),
    metric: str(o.metric) === "paid" ? "paid" : "downloads",
    settleDays: num(o.settle_days),
    windowDays: num(o.window_days),
    before: mapSpan(o.before),
    after: mapSpan(o.after),
    paidPer100Before: num(o.paid_per_100_before),
    paidPer100After: num(o.paid_per_100_after),
    pValue: num(o.p_value),
    verdict: VERDICTS.has(verdict) ? verdict : "too_few_events",
    readyOn: str(o.ready_on),
    overlaps: list(o.overlaps).map(str).filter(Boolean),
    country: str(o.country),
    sentence: str(o.sentence),
  };
}

function mapAlert(v: unknown): LensAlert {
  const o = rec(v);
  return {
    productId: str(o.product_id),
    kind: str(o.kind),
    severity: str(o.severity) === "high" ? "high" : "watch",
    date: str(o.date),
    observed: num(o.observed),
    expected: num(o.expected),
    pValue: num(o.p_value),
    sentence: str(o.sentence),
  };
}

function mapRun(v: unknown): LensRun {
  const o = rec(v);
  const verdict = str(o.verdict) as LensVerdict;
  return {
    productId: str(o.product_id),
    firstDate: str(o.first_date),
    lastDate: str(o.last_date),
    versions: num(o.versions),
    firstLabel: str(o.first_label),
    lastLabel: str(o.last_label),
    stillGoing: o.still_going === true,
    metric: str(o.metric) === "paid" ? "paid" : "downloads",
    windowDays: num(o.window_days),
    before: mapSpan(o.before),
    after: mapSpan(o.after),
    paidPer100Before: num(o.paid_per_100_before),
    paidPer100After: num(o.paid_per_100_after),
    pValue: num(o.p_value),
    verdict: VERDICTS.has(verdict) && verdict !== "confounded" ? verdict : "too_few_events",
    alsoInside: list(o.also_inside).map(str).filter(Boolean),
    sentence: str(o.sentence),
  };
}

function mapAds(v: unknown): LensAds | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  const t = rec(o.total);
  return {
    windowStart: str(o.window_start),
    windowEnd: str(o.window_end),
    rows: list(o.rows).map((x) => {
      const r = rec(x);
      return {
        productId: str(r.product_id),
        campaign: str(r.campaign),
        country: str(r.country),
        spendUsd: num(r.spend_usd),
        installs: num(r.installs),
        taps: num(r.taps),
        impressions: num(r.impressions),
        countryDownloads: num(r.country_downloads),
        countryPaid: num(r.country_paid),
        countryProceedsUsd: num(r.country_proceeds_usd),
        paidPer100Downloads: num(r.paid_per_100_downloads),
        estPaidFromAds: num(r.est_paid_from_ads),
        estProceedsUsd: num(r.est_proceeds_usd),
        returnPerDollar: num(r.return_per_dollar),
        whyNot: str(r.why_not),
      };
    }).filter((r) => r.campaign || r.country),
    total: { spendUsd: num(t.spend_usd), installs: num(t.installs), estProceedsUsd: num(t.est_proceeds_usd), returnPerDollar: num(t.return_per_dollar) },
  };
}

function mapRatings(v: unknown): LensRatings | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  return {
    date: str(o.date),
    since: str(o.since),
    count: num(o.count),
    average: num(o.average),
    byCountry: list(o.by_country).map((x) => {
      const r = rec(x);
      return { country: str(r.country), count: num(r.count), average: num(r.average) };
    }).filter((r) => r.country),
    daily: list(o.daily).map((x) => {
      const r = rec(x);
      return { date: str(r.date), count: num(r.count), average: num(r.average) };
    }).filter((d) => d.date),
  };
}

function mapWeb(v: unknown): LensWeb | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  return {
    windowStart: str(o.window_start),
    windowEnd: str(o.window_end),
    sites: list(o.sites).map(str).filter(Boolean),
    googleImpressions: num(o.google_impressions),
    googleClicks: num(o.google_clicks),
    siteVisits: num(o.site_visits),
    storePageViewsFromWeb: num(o.store_page_views_from_web),
    downloadsFromWeb: num(o.downloads_from_web),
    daysReported: num(o.days_reported),
    note: str(o.note),
  };
}

function mapSubscriptions(v: unknown): LensSubscriptions | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  const e = isObj(o.events) ? rec(o.events) : null;
  return {
    date: str(o.date),
    paying: num(o.paying),
    trials: num(o.trials),
    daily: list(o.daily).map((x) => {
      const r = rec(x);
      return { date: str(r.date), paying: num(r.paying), trials: num(r.trials) };
    }).filter((d) => d.date),
    events: e
      ? {
          windowStart: str(e.window_start),
          windowEnd: str(e.window_end),
          trialStarts: num(e.trial_starts),
          trialConverted: num(e.trial_converted),
          paidStarts: num(e.paid_starts),
          renewals: num(e.renewals),
          cancels: num(e.cancels),
          refunds: num(e.refunds),
          cameBack: num(e.came_back),
        }
      : null,
    eventsWhyNot: str(o.events_why_not),
  };
}

export function mapFunnelLens(v: unknown): FunnelLens | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  const src = isObj(o.sources) ? rec(o.sources) : null;
  const cty = isObj(o.countries) ? rec(o.countries) : null;
  const total = rec(cty?.total);
  return {
    windowStart: str(o.window_start),
    windowEnd: str(o.window_end),
    readable: str(rec(o.readable).sentence),
    sources: src
      ? {
          daysReported: num(src.days_reported),
          rows: list(src.rows).map((x) => {
            const r = rec(x);
            return { id: str(r.id), impressions: num(r.impressions), pageViews: num(r.page_views), gets: num(r.gets), downloads: num(r.downloads) };
          }).filter((r) => r.id),
        }
      : null,
    countries: cty
      ? {
          rows: list(cty.rows).map((x) => {
            const r = rec(x);
            return { country: str(r.country), downloads: num(r.downloads), paid: num(r.paid), proceedsUsd: num(r.proceeds_usd) };
          }).filter((r) => r.country),
          total: { downloads: num(total.downloads), paid: num(total.paid), proceedsUsd: num(total.proceeds_usd) },
        }
      : null,
    changes: list(o.changes).map(mapChange).filter((c) => c.date && c.label),
    alerts: list(o.alerts).map(mapAlert).filter((a) => a.sentence),
    checks: list(o.checks).map((x) => {
      const r = rec(x);
      return { id: str(r.id), ran: r.ran === true, whyNot: str(r.why_not) };
    }).filter((c) => c.id),
    daily: list(o.daily).map((x) => {
      const r = rec(x);
      return { date: str(r.date), impressions: num(r.impressions), pageViews: num(r.page_views), downloads: num(r.downloads), paid: num(r.paid) };
    }).filter((d) => d.date),
    runs: list(o.runs).map(mapRun).filter((r) => r.firstDate && r.lastDate),
    ads: mapAds(o.ads),
    ratings: mapRatings(o.ratings),
    web: mapWeb(o.web),
    subscriptions: mapSubscriptions(o.subscriptions),
  };
}

const KIND_WORDS: Record<string, string> = {
  version: "New version",
  price: "Price",
  store_page: "Store page",
  store_card: "Search card",
  ads: "Ads",
  app: "In the app",
  rating: "Rating",
};

export function changeKindWords(kind: string): string {
  return KIND_WORDS[kind] ?? "Change";
}

const VERDICT_WORDS: Record<LensVerdict, string> = {
  up: "Up",
  down: "Down",
  no_detectable_change: "No clear change",
  too_few_events: "Too few to tell",
  too_early: "Too early",
  confounded: "Mixed with another change",
};

export function verdictWords(c: Pick<LensChange, "verdict" | "readyOn">): string {
  if (c.verdict === "too_early" && c.readyOn) return `Too early, readable ${shortDay(c.readyOn)}`;
  return VERDICT_WORDS[c.verdict];
}

export function verdictTone(v: LensVerdict): "good" | "bad" | "seam" | "quiet" {
  if (v === "up") return "good";
  if (v === "down") return "bad";
  if (v === "confounded") return "seam";
  return "quiet";
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

export function shortDay(iso: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  if (!m) return iso;
  return `${MONTHS[Number(m[2]) - 1]} ${Number(m[3])}`;
}

const CHECK_WORDS: Record<string, string> = {
  downloads: "downloads",
  paid: "payments",
  refunds: "refunds",
  views: "store views",
  stopped: "downloads stopping",
};

export function checkWords(id: string): string {
  return CHECK_WORDS[id] ?? id.replace(/_/g, " ");
}

const SOURCE_WORDS: Record<string, string> = {
  search: "App Store search",
  browse: "Browsing the App Store",
  web: "Websites",
  apps: "Other apps",
  other: "Everywhere else",
};

export function sourceWords(id: string): string {
  return SOURCE_WORDS[id] ?? id.replace(/_/g, " ");
}

export function addDays(iso: string, days: number): string {
  const t = Date.parse(`${iso.slice(0, 10)}T00:00:00Z`);
  return Number.isNaN(t) ? "" : new Date(t + days * 86_400_000).toISOString().slice(0, 10);
}

let regionNames: Intl.DisplayNames | null = null;

export function countryName(code: string): string {
  try {
    regionNames ??= new Intl.DisplayNames(["en"], { type: "region" });
    return regionNames.of(code.toUpperCase()) ?? code;
  } catch {
    return code;
  }
}
