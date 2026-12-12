import type { FunnelStep } from "@/lib/growth";
import { mapFunnelLens, type FunnelLens } from "@/lib/funnel-lens";

export type FunnelTone = "good" | "bad" | "neutral";

export type FunnelTransition = {
  id: string;
  from: string;
  to: string;
  rate: number | null;
  previousRate: number | null;
  middle: number | null;
  nFrom: number | null;
  nTo: number | null;
  comparisonNote?: string;
  judgeable: boolean;
  tone: FunnelTone;
};

export type FunnelLeak = { transitionId: string; kind: "below_middle" | "fell" | string; sentence: string };

export type FunnelWorth = { usdMonth: number | null; downloadsMonth: number | null; basis: string };

export type FunnelBoardEntry = {
  productId: string;
  name: string;
  model: string;
  transitions: FunnelTransition[];
  biggestLeak: FunnelLeak | null;
  worth: FunnelWorth | null;
  appCount: number | null;
};

export type FunnelBoard = {
  windowStart: string;
  windowEnd: string;
  middle: Record<string, number>;
  apps: FunnelBoardEntry[];
  all: FunnelBoardEntry | null;
  tooFew: string[];
  freeByDesign: string[];
  lens: FunnelLens | null;
};

type Raw = Record<string, unknown>;
const rec = (v: unknown): Raw => (v && typeof v === "object" && !Array.isArray(v) ? (v as Raw) : {});
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const str = (v: unknown): string => (typeof v === "string" ? v : "");
const num = (v: unknown): number | null => (typeof v === "number" && Number.isFinite(v) ? v : null);

const TONES = new Set<FunnelTone>(["good", "bad", "neutral"]);

function mapTransition(v: unknown): FunnelTransition {
  const o = rec(v);
  return {
    id: str(o.id),
    from: str(o.from),
    to: str(o.to),
    rate: num(o.rate),
    previousRate: num(o.previous_rate),
    middle: num(o.middle),
    nFrom: num(o.n_from),
    nTo: num(o.n_to),
    comparisonNote: str(o.comparison_note),
    judgeable: o.judgeable === true,
    tone: TONES.has(str(o.tone) as FunnelTone) ? (str(o.tone) as FunnelTone) : "neutral",
  };
}

function mapEntry(v: unknown): FunnelBoardEntry {
  const o = rec(v);
  const leak = o.biggest_leak && typeof o.biggest_leak === "object" ? rec(o.biggest_leak) : null;
  const worth = o.worth && typeof o.worth === "object" ? rec(o.worth) : null;
  return {
    productId: str(o.product_id),
    name: str(o.name) || str(o.product_id).replace(/^product:/, ""),
    model: str(o.model),
    transitions: list(o.transitions).map(mapTransition).filter((t) => t.id && t.from && t.to),
    biggestLeak: leak && str(leak.transition_id) ? { transitionId: str(leak.transition_id), kind: str(leak.kind), sentence: str(leak.sentence) } : null,
    worth: worth ? { usdMonth: num(worth.usd_month), downloadsMonth: num(worth.downloads_month), basis: str(worth.basis) } : null,
    appCount: num(o.app_count),
  };
}

export function mapFunnelBoard(v: unknown): FunnelBoard | null {
  if (!v || typeof v !== "object" || Array.isArray(v)) return null;
  const o = rec(v);
  const middle: Record<string, number> = {};
  for (const [id, rate] of Object.entries(rec(o.middle))) {
    const value = num(rate);
    if (value != null) middle[id] = value;
  }
  return {
    windowStart: str(o.window_start),
    windowEnd: str(o.window_end),
    middle,
    apps: list(o.apps).map(mapEntry).filter((a) => a.productId),
    all: o.all && typeof o.all === "object" ? mapEntry(o.all) : null,
    tooFew: list(o.too_few).map(str).filter(Boolean),
    freeByDesign: list(o.free_by_design).map(str).filter(Boolean),
    lens: mapFunnelLens(o.lens),
  };
}

type StepWords = { name: string; people: string; did: string; leak: string };

const STEP_WORDS: Record<string, StepWords> = {
  seen: { name: "Saw it", people: "viewers", did: "saw it", leak: "Getting seen" },
  page: { name: "Opened page", people: "page visitors", did: "opened the page", leak: "Store card" },
  download: { name: "Downloaded", people: "downloaders", did: "downloaded", leak: "Store page" },
  opened: { name: "Opened the app", people: "people who opened it", did: "opened the app", leak: "First open" },
  activated: { name: "Got started", people: "people who got started", did: "got started", leak: "Getting started" },
  paywall: { name: "Reached the paywall", people: "people who saw the paywall", did: "reached the paywall", leak: "Reaching the paywall" },
  paid: { name: "Paid", people: "payers", did: "paid", leak: "Buying" },
  refunded: { name: "Refunded", people: "refunds", did: "asked for a refund", leak: "Refunds" },
  trial: { name: "Free trials", people: "trial starters", did: "started a free trial", leak: "Starting a trial" },
  first_payment: { name: "First payment", people: "first payers", did: "paid the first time", leak: "First payment" },
  renewed: { name: "Renewed", people: "renewals", did: "renewed", leak: "Renewals" },
  came_back: { name: "Came back on day 7", people: "people who came back", did: "came back on day 7", leak: "Coming back" },
};

const STEP_ALIASES: Record<string, string> = {
  impressions: "seen",
  saw: "seen",
  product_page_views: "page",
  page_views: "page",
  first_time_downloads: "download",
  downloads: "download",
  downloaded: "download",
  units: "download",
  opened_app: "opened",
  first_open: "opened",
  sessions: "opened",
  activation: "activated",
  activated_7d: "activated",
  paywall_views: "paywall",
  paywall_7d: "paywall",
  purchases: "paid",
  purchased: "paid",
  purchased_30d: "paid",
  iap_units: "paid",
  refunds: "refunded",
  trials: "trial",
  trial_started: "trial",
  first_payments: "first_payment",
  renewals: "renewed",
  retained_d7: "came_back",
  came_back_d7: "came_back",
};

export function stepKey(id: string): string {
  return STEP_ALIASES[id] ?? id;
}

function humanize(id: string): string {
  const t = id.replace(/[_-]+/g, " ").trim();
  return t ? t.charAt(0).toUpperCase() + t.slice(1) : id;
}

function wordsFor(id: string, label = ""): StepWords {
  const known = STEP_WORDS[stepKey(id)];
  if (known) return known;
  const name = label || humanize(id);
  return { name, people: `people at "${name.toLowerCase()}"`, did: `reached "${name.toLowerCase()}"`, leak: name };
}

export function stepName(id: string, label = ""): string {
  return wordsFor(id, label).name;
}

export function stepPeople(id: string): string {
  return wordsFor(id).people;
}

export function leakTitle(t: Pick<FunnelTransition, "to">, kind = ""): string {
  const name = wordsFor(t.to).leak;
  return kind === "fell" ? `${name} fell` : name;
}

export function percent(rate: number | null | undefined): string {
  if (rate == null) return "—";
  return `${(rate * 100).toFixed(1)}%`;
}

export function transitionWords(t: Pick<FunnelTransition, "from" | "to" | "rate">): string {
  return `${percent(t.rate)} of ${wordsFor(t.from).people} ${wordsFor(t.to).did}`;
}

const SHORT_STEPS = new Set(["page", "download"]);

export function moveWords(t: Pick<FunnelTransition, "from" | "to">): string {
  return SHORT_STEPS.has(stepKey(t.to)) ? wordsFor(t.to).did : `of ${wordsFor(t.from).people} ${wordsFor(t.to).did}`;
}

export function shortTransitionWords(t: Pick<FunnelTransition, "from" | "to" | "rate">): string {
  return SHORT_STEPS.has(stepKey(t.to)) ? `${percent(t.rate)} ${wordsFor(t.to).did}` : transitionWords(t);
}

const MODEL_WORDS: Record<string, string> = {
  one_time: "One-time purchase",
  onetime: "One-time purchase",
  monthly: "Monthly plan",
  subscription: "Monthly plan",
  free: "Free",
};

export function modelWords(model: string): string {
  return MODEL_WORDS[model] ?? (model ? humanize(model) : "");
}

const GENERIC_BLIND_NOTE = /nothing measures this|no data yet|^$/i;

const DARK_SOURCE: Record<string, string> = {
  opened: "Apple's App Sessions report would light this, with no code in the app.",
  activated: "Only a count inside the app would light this.",
  paywall: "Only a count inside the app would light this.",
  refunded: "Apple's sales report lists refunds; it would light this.",
  trial: "Apple's subscription event report would light this.",
  first_payment: "Apple's subscription event report would light this.",
  renewed: "Apple's subscription event report would light this.",
  came_back: "Apple's App Sessions report would light this.",
};

export function darkStepSource(step: Pick<FunnelStep, "id" | "note">): string {
  if (step.note && !GENERIC_BLIND_NOTE.test(step.note.trim())) return step.note;
  return DARK_SOURCE[stepKey(step.id)] ?? "Nothing measures this step yet.";
}

export function isDark(step: Pick<FunnelStep, "value" | "status">): boolean {
  return step.value == null || step.status === "blind" || step.status === "unknown" || step.status === "not_applicable";
}

export type BoardColumn = { id: string; from: string; to: string; ids: string[] };

const PAID_KEYS = new Set(["paid", "first_payment"]);

export function boardColumns(board: FunnelBoard): BoardColumn[] {
  const out: BoardColumn[] = [];
  for (const entry of [...(board.all ? [board.all] : []), ...board.apps]) {
    for (const t of entry.transitions) {
      if (out.some((c) => c.ids.includes(t.id))) continue;
      const paid = PAID_KEYS.has(stepKey(t.to));
      const same = paid ? out.find((c) => c.from === t.from && PAID_KEYS.has(stepKey(c.to))) : undefined;
      if (same) same.ids.push(t.id);
      else out.push({ id: t.id, from: t.from, to: t.to, ids: [t.id] });
    }
  }
  return out;
}

export function entryFor(board: FunnelBoard | null, productId: string, aliases: readonly string[] = []): FunnelBoardEntry | null {
  if (!board) return null;
  const ids = new Set([productId, ...aliases]);
  return board.apps.find((a) => ids.has(a.productId)) ?? null;
}

export function worthWords(worth: FunnelWorth | null): { value: string; unit: string } | null {
  if (!worth) return null;
  if (worth.usdMonth != null) return { value: `≈ $${Math.round(worth.usdMonth).toLocaleString("en-US")}`, unit: "a month" };
  if (worth.downloadsMonth != null) return { value: `+${Math.round(worth.downloadsMonth).toLocaleString("en-US")}`, unit: "downloads a month" };
  return null;
}

export function leakBasisWords(leak: FunnelLeak | null): string {
  if (!leak) return "";
  return leak.kind === "fell" ? "back to its own earlier rate" : "at your apps' middle";
}
