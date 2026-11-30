export type LensSourceRow = { id: string; impressions: number | null; gets: number | null; downloads: number | null };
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
export type FunnelLens = {
  windowStart: string;
  windowEnd: string;
  sources: LensSources | null;
  countries: LensCountries | null;
  changes: LensChange[];
  alerts: LensAlert[];
  checks: LensCheck[];
  daily: LensDay[];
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

export function mapFunnelLens(v: unknown): FunnelLens | null {
  if (!isObj(v)) return null;
  const o = rec(v);
  const src = isObj(o.sources) ? rec(o.sources) : null;
  const cty = isObj(o.countries) ? rec(o.countries) : null;
  const total = rec(cty?.total);
  return {
    windowStart: str(o.window_start),
    windowEnd: str(o.window_end),
    sources: src
      ? {
          daysReported: num(src.days_reported),
          rows: list(src.rows).map((x) => {
            const r = rec(x);
            return { id: str(r.id), impressions: num(r.impressions), gets: num(r.gets), downloads: num(r.downloads) };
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
  };
}

const KIND_WORDS: Record<string, string> = {
  version: "New version",
  price: "Price",
  store_page: "Store page",
  store_card: "Search card",
  ads: "Ads",
  app: "In the app",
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

const SOURCE_WORDS: Record<string, string> = { search: "App Store search", other: "Everywhere else" };

export function sourceWords(id: string): string {
  return SOURCE_WORDS[id] ?? id.replace(/_/g, " ");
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
