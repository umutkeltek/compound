import Link from "next/link";
import type { ReactNode } from "react";

import { AppGlyph, Panel } from "@/components/growth/GrowthKit";
import { ArrowDownIcon, ArrowUpIcon, CheckIcon } from "@/components/kit/icons";
import { TooltipCard } from "@/components/kit/TooltipCard";
import {
  addDays,
  changeKindWords,
  checkWords,
  countryName,
  shortDay,
  sourceWords,
  verdictTone,
  verdictWords,
  type FunnelLens,
  type LensAlert,
  type LensChange,
  type LensAds,
  type LensCountries,
  type LensRatings,
  type LensDay,
  type LensRun,
  type LensSourceRow,
  type LensSources,
  type LensSubscriptions,
  type LensWeb,
} from "@/lib/funnel-lens";
import type { GrowthApp } from "@/lib/growth";
import { appHref } from "@/lib/links";

type AppRef = { productId: string; name: string };

const PEOPLE = "var(--viz-2)";
const MONEY = "var(--viz-1)";
const PEOPLE_SOFT = "color-mix(in srgb, var(--viz-2) 50%, var(--faint))";

function count(n: number | null | undefined): string {
  return n == null ? "—" : Math.round(n).toLocaleString("en-US");
}

function oneDecimal(n: number | null | undefined): string {
  if (n == null) return "—";
  return n >= 10 ? Math.round(n).toLocaleString("en-US") : n.toFixed(1);
}

function dollars(n: number | null | undefined): string {
  if (n == null) return "—";
  return `$${Math.round(n).toLocaleString("en-US")}`;
}

function share(part: number | null, whole: number | null): number | null {
  return part == null || !whole ? null : part / whole;
}

function pct(r: number | null): string {
  return r == null ? "—" : `${(r * 100).toFixed(r < 0.1 ? 1 : 0)}%`;
}

function listWords(items: string[]): string {
  if (items.length <= 1) return items.join("");
  return `${items.slice(0, -1).join(", ")} and ${items[items.length - 1]}`;
}

const TONE_TEXT: Record<string, string> = { good: "text-good", bad: "text-crit", seam: "text-seam", quiet: "text-muted" };
const TONE_CHIP: Record<string, string> = {
  good: "bg-good-soft text-good ring-good-line",
  bad: "bg-crit-soft text-crit ring-crit-line",
  seam: "bg-seam-soft text-seam ring-seam-line",
  quiet: "bg-soft-2 text-muted ring-hair",
};
const TONE_LINE: Record<string, string> = { good: "var(--good-fg)", bad: "var(--crit-fg)", seam: "var(--seam-fg)", quiet: "var(--faint)" };

const ALERT_WORDS: Record<string, string> = {
  downloads_stopped: "Downloads stopped",
  downloads_fell: "Downloads fell",
  paid_fell: "Payments fell",
  refunds_jumped: "Refunds jumped",
  views_fell: "Store views fell",
};

function AppTag({ productId, names }: { productId: string; names: Map<string, string> }) {
  const name = names.get(productId) ?? productId.replace(/^product:/, "");
  return (
    <Link href={appHref(productId)} className="inline-flex min-w-0 items-center gap-1.5 font-semibold text-ink hover:underline">
      <AppGlyph productId={productId} name={name} size="sm" />
      <span className="truncate">{name}</span>
    </Link>
  );
}

function AlertBars({ a }: { a: LensAlert }) {
  const up = a.kind === "refunds_jumped";
  const max = Math.max(a.observed ?? 0, a.expected ?? 0, 1);
  const rows: { label: string; v: number | null; color: string }[] = [
    { label: a.kind === "downloads_stopped" ? "Last 3 days" : "Last 7 days", v: a.observed, color: a.severity === "high" ? "var(--crit-fg)" : "var(--seam-fg)" },
    { label: "Usual", v: a.expected, color: "var(--faint)" },
  ];
  return (
    <div className="flex w-40 shrink-0 flex-col gap-1.5" aria-label={`${count(a.observed)} against about ${count(a.expected)} usual`}>
      {rows.map((r) => (
        <div key={r.label} className="flex flex-col gap-0.5">
          <span className="flex justify-between text-2xs text-muted">
            <span>{r.label}</span>
            <span className="tabular-nums text-ink">{r.label === "Usual" ? "about " : ""}{r.v != null && r.v < 10 && r.label === "Usual" ? r.v.toFixed(1) : count(r.v)}</span>
          </span>
          <span className="block h-1.5 w-full rounded-pill bg-panel/70">
            <span className="block h-full rounded-pill" style={{ width: `${Math.max(3, ((r.v ?? 0) / max) * 100)}%`, background: r.color, opacity: r.label === "Usual" && !up ? 0.6 : 1 }} />
          </span>
        </div>
      ))}
    </div>
  );
}

export function HealthStrip({ lens, apps, appScope = false }: { lens: FunnelLens; apps: readonly AppRef[]; appScope?: boolean }) {
  const names = new Map(apps.map((a) => [a.productId, a.name]));
  const ran = lens.checks.filter((c) => c.ran);
  const skipped = lens.checks.filter((c) => !c.ran);
  const end = lens.alerts[0]?.date || lens.windowEnd;
  if (!lens.alerts.length) {
    if (!ran.length) {
      return (
        <div data-health-strip="unchecked" className="rounded-2xl border border-dashed border-hair bg-soft px-4 py-3 text-sm text-muted">
          Too little history to check {appScope ? "this app" : "your apps"} for sudden drops yet. A check needs 4 weeks of daily numbers.
        </div>
      );
    }
    return (
      <div data-health-strip="clear" className="flex flex-col gap-1 rounded-2xl border border-good-line bg-good-soft px-4 py-3">
        <span className="flex items-center gap-2 text-sm font-semibold text-ink">
          <span className="grid h-5 w-5 shrink-0 place-items-center rounded-full bg-good text-panel" aria-hidden>
            <CheckIcon size={12} />
          </span>
          Nothing broke in the 7 days{end ? ` to ${shortDay(end)}` : ""}.
        </span>
        <span className="pl-7 text-xs text-muted">
          Checked {listWords(ran.map((c) => checkWords(c.id)))} against the 4 weeks before{appScope ? "" : ", for every app with enough history"}.
        </span>
        {skipped.length ? (
          <span className="pl-7 text-2xs text-faint">
            Not checked yet: {skipped.map((c) => `${checkWords(c.id)}${c.whyNot ? ` (${c.whyNot})` : ""}`).join("; ")}.
          </span>
        ) : null}
      </div>
    );
  }
  return (
    <ul data-health-strip="alerts" className="flex flex-col gap-2">
      {lens.alerts.map((a, i) => {
        const high = a.severity === "high";
        const Icon = a.kind === "refunds_jumped" ? ArrowUpIcon : ArrowDownIcon;
        return (
          <li key={`${a.productId}-${a.kind}-${i}`} className={`flex flex-wrap items-center gap-x-4 gap-y-2 rounded-2xl border px-4 py-3 ${high ? "border-crit-line bg-crit-soft" : "border-seam-line bg-seam-soft"}`}>
            <span className={`grid h-7 w-7 shrink-0 place-items-center rounded-full ${high ? "bg-crit" : "bg-seam"} text-panel`} aria-hidden>
              <Icon size={14} />
            </span>
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="flex flex-wrap items-center gap-x-2 text-sm">
                {appScope ? null : <AppTag productId={a.productId} names={names} />}
                <span className={`font-semibold ${high ? "text-crit" : "text-seam"}`}>{ALERT_WORDS[a.kind] ?? "Something changed"}</span>
                <span className="text-2xs text-muted">{high ? "needs a look today" : "worth watching"}</span>
              </span>
              <span className="text-sm leading-snug text-ink">{a.sentence}</span>
            </div>
            <AlertBars a={a} />
          </li>
        );
      })}
    </ul>
  );
}

type Strip = { key: "impressions" | "downloads" | "paid"; label: string; unit: string; color: string };
const STRIPS: Strip[] = [
  { key: "impressions", label: "Saw it", unit: "saw it", color: PEOPLE_SOFT },
  { key: "downloads", label: "Downloaded", unit: "downloaded", color: PEOPLE },
  { key: "paid", label: "Paid", unit: "paid", color: MONEY },
];

type Placed = { c: LensChange; x: number };

function dayGroups(marks: readonly Placed[]): { x: number; items: Placed[] }[] {
  const out: { x: number; items: Placed[] }[] = [];
  for (const m of marks) {
    const last = out[out.length - 1];
    if (last && last.items[0].c.date === m.c.date) last.items.push(m);
    else out.push({ x: m.x, items: [m] });
  }
  return out;
}

const PILL_GAP = 10;

function nearGroups(days: readonly { x: number; items: Placed[] }[]): { x: number; items: Placed[] }[] {
  const out: { x: number; first: number; items: Placed[] }[] = [];
  for (const d of days) {
    const last = out[out.length - 1];
    if (last && d.x - last.first < PILL_GAP) {
      last.items.push(...d.items);
      last.x = (last.first + d.x) / 2;
    } else out.push({ x: d.x, first: d.x, items: [...d.items] });
  }
  return out.map(({ x, items }) => ({ x, items }));
}

function spanWords(items: readonly LensChange[]): string {
  const first = shortDay(items[0].date);
  const last = shortDay(items[items.length - 1].date);
  return first === last ? first : `${first} – ${last}`;
}

const TONE_RANK: Record<string, number> = { bad: 3, good: 2, seam: 1, quiet: 0 };

function dayTone(items: readonly Placed[]): string {
  return items.map((m) => verdictTone(m.c.verdict)).sort((a, b) => (TONE_RANK[b] ?? 0) - (TONE_RANK[a] ?? 0))[0] ?? "quiet";
}

const DAY_TIP_LIMIT = 6;

function DayTip({ items, names, showApp }: { items: LensChange[]; names: Map<string, string>; showApp: boolean }) {
  if (items.length === 1) return <ChangeTip c={items[0]} names={names} showApp={showApp} />;
  const more = items.length - DAY_TIP_LIMIT;
  return (
    <div className="flex max-w-xs flex-col gap-1.5">
      <div className="font-semibold leading-snug text-ink">{spanWords(items)}: {items.length} changes</div>
      <ul className="flex flex-col gap-1">
        {items.slice(0, DAY_TIP_LIMIT).map((c) => (
          <li key={`${c.productId}-${c.kind}-${c.label}`} className="leading-snug [overflow-wrap:anywhere]">
            <span className="text-ink">{showApp ? `${names.get(c.productId) ?? ""} · ` : ""}{changeKindWords(c.kind)} {c.label}</span>
            <span className={`ml-1 text-2xs font-semibold ${TONE_TEXT[verdictTone(c.verdict)]}`}>{verdictWords(c)}</span>
          </li>
        ))}
      </ul>
      {more > 0 ? <div className="text-2xs text-muted">and {more} more in the list below</div> : null}
    </div>
  );
}

function ChangeTip({ c, names, showApp }: { c: LensChange; names: Map<string, string>; showApp: boolean }) {
  const tone = verdictTone(c.verdict);
  return (
    <div className="flex max-w-xs flex-col gap-1.5 [overflow-wrap:anywhere]">
      <div className="font-semibold leading-snug text-ink">
        {showApp ? `${names.get(c.productId) ?? ""} · ` : ""}
        {changeKindWords(c.kind)} {c.label}
      </div>
      <div className="text-2xs text-muted">{shortDay(c.date)}{c.detail ? ` · ${c.detail}` : ""}</div>
      <div className={`text-xs font-semibold ${TONE_TEXT[tone]}`}>{verdictWords(c)}</div>
      <p className="leading-snug text-muted">{c.sentence}</p>
    </div>
  );
}

const VERSION_TICK: Record<string, string> = { good: "var(--good-fg)", bad: "var(--crit-fg)", seam: "var(--muted)", quiet: "var(--muted)" };

export function DayTimeline({ daily, changes, apps, runs = [], showApp = false }: { daily: readonly LensDay[]; changes: readonly LensChange[]; apps: readonly AppRef[]; runs?: readonly LensRun[]; showApp?: boolean }) {
  const names = new Map(apps.map((a) => [a.productId, a.name]));
  const strips = STRIPS.filter((s) => daily.some((d) => d[s.key] != null));
  if (!daily.length || !strips.length) return <p className="text-sm text-muted">No daily numbers yet.</p>;
  const n = daily.length;
  const index = new Map(daily.map((d, i) => [d.date, i]));
  const placed = changes
    .filter((c) => index.has(c.date))
    .map((c) => ({ c, x: (((index.get(c.date) ?? 0) + 0.5) / n) * 100 }))
    .sort((a, b) => a.x - b.x);
  const versions = placed.filter((m) => m.c.kind === "version");
  const marks = placed.filter((m) => m.c.kind !== "version");
  const markDays = dayGroups(marks);
  const pills = nearGroups(markDays);
  const months = daily.map((d, i) => ({ d, i })).filter(({ d, i }) => d.date.endsWith("-01") || i === 0);
  return (
    <div className="flex flex-col gap-2" data-day-timeline>
      <div className="grid grid-cols-1 gap-x-3 sm:grid-cols-[6.5rem_minmax(0,1fr)]">
        {markDays.length ? (
          <div className="contents">
            <div className="flex items-baseline gap-2 pt-2 sm:flex-col sm:justify-center sm:gap-0 sm:border-b sm:border-hair-2 sm:py-1.5 sm:pr-1">
              <span className="text-xs font-medium text-ink">Other changes</span>
              <span className="text-2xs tabular-nums text-faint">{marks.length} in these days</span>
            </div>
            <div className="relative h-7 border-b border-hair-2" data-change-marks>
              {pills.map((g) => {
                const tone = dayTone(g.items);
                return (
                  <TooltipCard
                    key={`marks-${g.items[0].c.date}`}
                    side="top"
                    trigger={
                      <span
                        tabIndex={0}
                        className={`absolute top-1.5 inline-flex h-4 min-w-4 -translate-x-1/2 cursor-default items-center justify-center rounded-pill px-1 text-[10px] font-semibold leading-none tabular-nums ring-1 outline-none focus-visible:ring-2 focus-visible:ring-work ${TONE_CHIP[tone]}`}
                        style={{ left: `${g.x}%` }}
                      >
                        {g.items.length > 1 ? g.items.length : <span className="h-1.5 w-1.5 rounded-full" style={{ background: TONE_LINE[tone] }} aria-hidden />}
                        <span className="sr-only">{`${spanWords(g.items.map((m) => m.c))}: ${g.items.map(({ c }) => `${showApp ? `${names.get(c.productId) ?? ""} ` : ""}${c.label}`).join("; ")}`}</span>
                      </span>
                    }
                  >
                    <DayTip items={g.items.map((m) => m.c)} names={names} showApp={showApp} />
                  </TooltipCard>
                );
              })}
            </div>
          </div>
        ) : null}
        {versions.length ? (
          <div className="contents">
            <div className="flex items-baseline gap-2 pt-2 sm:flex-col sm:justify-center sm:gap-0 sm:border-b sm:border-hair-2 sm:py-1.5 sm:pr-1">
              <span className="text-xs font-medium text-ink">New versions</span>
              <span className="text-2xs tabular-nums text-faint">{versions.length} in these days</span>
            </div>
            <div className="relative h-7 border-b border-hair-2" data-version-ticks>
              {runs.map((r) => {
                const first = daily.findIndex((d) => d.date >= r.firstDate);
                const lastAt = daily.map((d) => d.date <= r.lastDate).lastIndexOf(true);
                if (first < 0 || lastAt < first) return null;
                return (
                  <span
                    key={`band-${r.productId}-${r.firstDate}`}
                    className="absolute inset-y-1 rounded-md bg-soft-2 ring-1 ring-hair"
                    style={{ left: `${(first / n) * 100}%`, width: `${Math.max(1, ((lastAt - first + 1) / n) * 100)}%` }}
                    title={`${names.get(r.productId) ?? ""} ${count(r.versions)} releases ${shortDay(r.firstDate)} – ${shortDay(r.lastDate)}, judged together: ${verdictWords({ verdict: r.verdict, readyOn: "" })}`}
                    aria-hidden
                  />
                );
              })}
              {versions.map(({ c, x }) => (
                <TooltipCard
                  key={`${c.productId}-${c.date}-${c.label}`}
                  side="top"
                  trigger={
                    <span
                      tabIndex={0}
                      className="absolute top-1.5 h-4 w-1.5 -translate-x-1/2 cursor-default rounded-pill outline-none ring-2 ring-panel focus-visible:ring-work"
                      style={{ left: `${x}%`, background: VERSION_TICK[verdictTone(c.verdict)] }}
                      aria-label={`${names.get(c.productId) ?? ""} version ${c.label}, ${shortDay(c.date)}: ${verdictWords(c)}`}
                    />
                  }
                >
                  <ChangeTip c={c} names={names} showApp={showApp} />
                </TooltipCard>
              ))}
            </div>
          </div>
        ) : null}
        {strips.map((s) => {
          const max = Math.max(...daily.map((d) => d[s.key] ?? 0), 1);
          return (
            <div key={s.key} className="contents">
              <div className="flex items-baseline gap-2 pt-2 sm:flex-col sm:justify-center sm:gap-0 sm:border-b sm:border-hair-2 sm:py-1.5 sm:pr-1">
                <span className="flex items-center gap-1.5 text-xs font-medium text-ink">
                  <span className="h-2 w-2 shrink-0 rounded-sm" style={{ background: s.color }} aria-hidden />
                  {s.label}
                </span>
                <span className="text-2xs tabular-nums text-faint">up to {count(max)} a day</span>
              </div>
              <div className="relative h-14 border-b border-hair-2">
                <svg viewBox={`0 0 ${n * 10} 100`} preserveAspectRatio="none" className="absolute inset-0 h-full w-full" role="img" aria-label={`${s.label} per day, ${shortDay(daily[0].date)} to ${shortDay(daily[n - 1].date)}`}>
                  {daily.map((d, i) => {
                    const v = d[s.key];
                    const h = v == null ? 0 : v > 0 ? Math.max(3, (v / max) * 96) : 0;
                    return (
                      <g key={d.date}>
                        <rect x={i * 10} y={0} width={10} height={100} fill={v == null ? "var(--soft-2)" : "transparent"}>
                          <title>{`${shortDay(d.date)}: ${v == null ? "no numbers from Apple" : `${count(v)} ${s.unit}`}`}</title>
                        </rect>
                        {h ? <rect x={i * 10 + 1.5} y={100 - h} width={7} height={h} rx={1.5} fill={s.color} pointerEvents="none" /> : null}
                      </g>
                    );
                  })}
                </svg>
                {markDays.map((g) => (
                  <span key={`${s.key}-${g.items[0].c.date}`} className="pointer-events-none absolute inset-y-0 border-l border-dashed" style={{ left: `${g.x}%`, borderColor: TONE_LINE[dayTone(g.items)] }} aria-hidden />
                ))}
              </div>
            </div>
          );
        })}
        <div className="hidden sm:block" />
        <div className="relative h-4">
          {months.map(({ d, i }) => (
            <span key={d.date} className="absolute text-2xs text-faint" style={{ left: `${(i / n) * 100}%` }}>
              {shortDay(d.date).replace(/ \d+$/, i === 0 && !d.date.endsWith("-01") ? ` ${Number(d.date.slice(8, 10))}` : "")}
            </span>
          ))}
        </div>
      </div>
      <p className="text-2xs text-faint">
        Each bar is one day; grey means Apple sent no number for that day. A dashed line marks a day with a store, price, ads or in-app change (a number counts the changes close together there), and each tick in &quot;New versions&quot; is a release; tap or hover one to see what it did. Every step has its own scale.
      </p>
    </div>
  );
}

type Judged = Pick<LensChange, "metric" | "before" | "after" | "paidPer100Before" | "paidPer100After">;

function SpanBars({ c, beforeLabel, afterLabel }: { c: Judged; beforeLabel?: string; afterLabel?: string }) {
  const b = c.before?.days ? (c.before.perDay ?? null) : null;
  const a = c.after?.days ? (c.after.perDay ?? null) : null;
  const max = Math.max(b ?? 0, a ?? 0, 0.0001);
  const unit = c.metric === "paid" ? "paid a day" : "downloads a day";
  const color = c.metric === "paid" ? MONEY : PEOPLE;
  const rows = [
    { label: beforeLabel ?? `${count(c.before?.days)} days before`, v: b, fill: "var(--faint)" },
    { label: afterLabel ?? `${count(c.after?.days)} days after`, v: a, fill: color },
  ];
  return (
    <div className="flex flex-col gap-1">
      {rows.map((r) => (
        <div key={r.label} className="grid items-center gap-2" style={{ gridTemplateColumns: "5.5rem minmax(0,1fr) 3rem" }}>
          <span className="text-2xs text-faint">{r.label}</span>
          <span className="block h-1.5 rounded-pill bg-soft-2">
            {r.v != null ? <span className="block h-full rounded-pill" style={{ width: `${Math.max(3, (r.v / max) * 100)}%`, background: r.fill }} /> : null}
          </span>
          <span className="text-right text-2xs tabular-nums text-ink">{oneDecimal(r.v)}</span>
        </div>
      ))}
      <span className="text-2xs text-faint">
        {unit}
        {c.paidPer100Before != null && c.paidPer100After != null ? ` · paid per 100 downloads ${oneDecimal(c.paidPer100Before)} → ${oneDecimal(c.paidPer100After)}` : ""}
      </span>
    </div>
  );
}

function VerdictChip({ c }: { c: LensChange }) {
  const tone = verdictTone(c.verdict);
  const Icon = c.verdict === "up" ? ArrowUpIcon : c.verdict === "down" ? ArrowDownIcon : null;
  const more = c.overlaps.length - 2;
  const words = c.verdict === "confounded" && c.overlaps.length ? `Mixed with ${c.overlaps.slice(0, 2).join(", ")}${more > 0 ? ` and ${more} more` : ""}` : verdictWords(c);
  return (
    <span className={`inline-flex w-fit items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-semibold ring-1 ${TONE_CHIP[tone]}`}>
      {Icon ? <Icon size={12} /> : null}
      {words}
    </span>
  );
}

const TRY_CODE = /\b[a-z][\w-]* try try_\w+:\s*/gi;
const SAME_WEEKS = /^(.*?) Other changes came in the same weeks \((.+)\), so this one cannot be read on its own\.(.*)$/s;

export function changeText(c: Pick<LensChange, "label" | "detail" | "sentence">): { title: string; more: string; said: string; others: string } {
  const label = c.label.trim();
  const stem = label.replace(/(\.\.\.|…)$/, "");
  const detail = (c.detail ?? "").replace(TRY_CODE, "").trim();
  const clean = (c.sentence ?? "").replace(TRY_CODE, "");
  const m = clean.match(SAME_WEEKS);
  const said = m ? `${m[1]} Other changes came in the same weeks, so this one cannot be read on its own.${m[3]}` : clean;
  const others = m ? m[2] : "";
  if (!detail || detail === label) return { title: label, more: "", said, others };
  if (detail.startsWith(stem)) return { title: detail, more: "", said, others };
  return { title: label, more: detail, said, others };
}

function ChangeRow({ c, names, showApp }: { c: LensChange; names: Map<string, string>; showApp: boolean }) {
  const { title, more, said, others } = changeText(c);
  return (
    <li className="grid grid-cols-1 gap-x-4 gap-y-2 border-b border-hair-2 py-3 last:border-0 md:grid-cols-[5rem_minmax(0,1fr)_15rem_11rem] md:items-start">
      <span className="flex items-baseline gap-2 md:flex-col md:gap-0">
        <span className="text-sm font-semibold tabular-nums text-ink">{shortDay(c.date)}</span>
        <span className="text-2xs text-faint">{changeKindWords(c.kind)}</span>
      </span>
      <span className="flex min-w-0 flex-col gap-0.5 [overflow-wrap:anywhere]">
        <span className="flex flex-wrap items-center gap-x-2 text-sm">
          {showApp ? <AppTag productId={c.productId} names={names} /> : null}
          <span className="line-clamp-3 font-semibold text-ink" title={title}>{title}</span>
        </span>
        {more ? <span className="line-clamp-3 text-xs text-muted" title={more}>{more}</span> : null}
        <span className="text-xs leading-snug text-muted">{said}</span>
        {others ? (
          <details className="mt-0.5">
            <summary className="cursor-pointer text-2xs font-medium text-muted hover:text-ink">Which other changes</summary>
            <p className="mt-1 text-2xs leading-snug text-muted">{others}</p>
          </details>
        ) : null}
      </span>
      <SpanBars c={c} />
      <VerdictChip c={c} />
    </li>
  );
}

const WAITING_SHOWN = 5;

function WaitingTable({ items, names, showApp }: { items: LensChange[]; names: Map<string, string>; showApp: boolean }) {
  const first = items.map((c) => c.readyOn).filter(Boolean).sort()[0] ?? "";
  const row = (c: LensChange) => {
    const { title, more } = changeText(c);
    return (
      <tr key={`${c.productId}-${c.kind}-${c.date}-${c.label}`} className="border-b border-hair-2 last:border-0 align-top">
        <td className="whitespace-nowrap py-2 pr-3 text-xs tabular-nums text-ink">{shortDay(c.date)}</td>
        <td className="min-w-0 py-2 pr-3 text-xs [overflow-wrap:anywhere]">
          <span className="flex flex-wrap items-center gap-x-1.5">
            {showApp ? <AppTag productId={c.productId} names={names} /> : null}
            <span className="text-faint">{changeKindWords(c.kind)}</span>
          </span>
          <span className="line-clamp-2 text-ink" title={more || title}>{title}</span>
        </td>
        <td className="whitespace-nowrap py-2 text-right text-xs tabular-nums text-muted">{c.readyOn ? shortDay(c.readyOn) : "—"}</td>
      </tr>
    );
  };
  return (
    <div className="flex flex-col gap-1 rounded-xl bg-soft px-3 py-2.5" data-change-waiting>
      <p className="text-sm text-ink">
        <span className="font-semibold">Waiting to be judged ({items.length})</span>{" "}
        <span className="text-muted">A change needs 7 days of final numbers after it{first ? `; the first can be read on ${shortDay(first)}` : ""}.</span>
      </p>
      <table className="w-full table-fixed">
        <colgroup>
          <col className="w-14" />
          <col />
          <col className="w-20" />
        </colgroup>
        <thead>
          <tr className="text-left text-2xs text-faint">
            <th className="py-1 pr-3 font-normal">Day</th>
            <th className="py-1 pr-3 font-normal">Change</th>
            <th className="py-1 text-right font-normal">Readable</th>
          </tr>
        </thead>
        <tbody>{items.slice(0, WAITING_SHOWN).map(row)}</tbody>
      </table>
      {items.length > WAITING_SHOWN ? (
        <details>
          <summary className="cursor-pointer py-1 text-xs font-medium text-muted hover:text-ink">{items.length - WAITING_SHOWN} more waiting</summary>
          <table className="w-full table-fixed">
            <colgroup>
              <col className="w-14" />
              <col />
              <col className="w-20" />
            </colgroup>
            <tbody>{items.slice(WAITING_SHOWN).map(row)}</tbody>
          </table>
        </details>
      ) : null}
    </div>
  );
}

type ChangeItem = { one: LensChange } | { many: LensChange[] };

const BUNCHED = new Set(["confounded", "too_early"]);

export function groupChanges(changes: readonly LensChange[]): ChangeItem[] {
  const runs = new Map<string, LensChange[]>();
  for (const c of changes) {
    if (c.kind !== "version" || !BUNCHED.has(c.verdict)) continue;
    runs.set(c.productId, [...(runs.get(c.productId) ?? []), c]);
  }
  const out: ChangeItem[] = [];
  const placed = new Set<string>();
  for (const c of changes) {
    const run = runs.get(c.productId);
    if (c.kind === "version" && BUNCHED.has(c.verdict) && run && run.length >= 3) {
      if (!placed.has(c.productId)) {
        placed.add(c.productId);
        out.push({ many: run });
      }
      continue;
    }
    out.push({ one: c });
  }
  return out;
}

function RunTicks({ run }: { run: LensChange[] }) {
  const newest = run[0];
  const oldest = run[run.length - 1];
  return (
    <span className="relative block h-4 w-full" aria-hidden>
      {run.map((c) => {
        const t0 = Date.parse(oldest.date);
        const t1 = Date.parse(newest.date);
        const x = t1 > t0 ? ((Date.parse(c.date) - t0) / (t1 - t0)) * 100 : 50;
        return <span key={`${c.date}-${c.label}`} className="absolute top-0 h-4 w-1 -translate-x-1/2 rounded-pill bg-muted ring-2 ring-panel" style={{ left: `${x}%` }} />;
      })}
    </span>
  );
}

function judgedFor(bunch: LensChange[], runs: readonly LensRun[]): LensRun | null {
  const newest = bunch[0];
  const oldest = bunch[bunch.length - 1];
  const hits = runs.filter((r) => r.productId === newest.productId && r.firstDate <= newest.date && r.lastDate >= oldest.date);
  return hits.sort((a, b) => (a.lastDate < b.lastDate ? 1 : -1))[0] ?? null;
}

const ALSO_MARK = " Also in these weeks: ";

function BunchRow({ run, names, showApp, judged }: { run: LensChange[]; names: Map<string, string>; showApp: boolean; judged: LensRun | null }) {
  const newest = run[0];
  const oldest = run[run.length - 1];
  const waiting = run.filter((c) => c.verdict === "too_early").length;
  const tone = judged ? verdictTone(judged.verdict) : "seam";
  const Icon = judged?.verdict === "up" ? ArrowUpIcon : judged?.verdict === "down" ? ArrowDownIcon : null;
  const afterDays = judged?.after?.days ?? 0;
  const cut = judged ? judged.sentence.indexOf(ALSO_MARK) : -1;
  const said = judged ? (cut >= 0 ? judged.sentence.slice(0, cut) : judged.sentence) : "";
  const also = judged && cut >= 0 ? judged.sentence.slice(cut + ALSO_MARK.length).replace(/\.$/, "") : "";
  return (
    <li className="grid grid-cols-1 gap-x-4 gap-y-2 border-b border-hair-2 py-3 last:border-0 md:grid-cols-[5rem_minmax(0,1fr)_15rem_11rem] md:items-start" data-version-run>
      <span className="flex flex-col">
        <span className="text-sm font-semibold tabular-nums text-ink">{spanWords([oldest, newest])}</span>
        <span className="text-2xs text-faint">New versions</span>
      </span>
      <span className="flex min-w-0 flex-col gap-0.5 [overflow-wrap:anywhere]">
        <span className="flex flex-wrap items-center gap-x-2 text-sm">
          {showApp ? <AppTag productId={newest.productId} names={names} /> : null}
          <span className="font-semibold text-ink">{run.length} versions</span>
          <span className="text-xs text-muted">{oldest.label} to {newest.label}</span>
        </span>
        <span className="text-xs leading-snug text-muted">
          Each came within 14 days of another, so one alone cannot be judged.
          {waiting ? ` ${waiting} ${waiting === 1 ? "is" : "are"} also too recent.` : ""}
          {judged ? " So they are judged together:" : " To read a release on its own, leave 2 weeks before the next one."}
        </span>
        {judged ? <span className="text-xs leading-snug text-ink">{said}</span> : null}
        {also ? (
          <details className="mt-0.5">
            <summary className="cursor-pointer text-2xs font-medium text-muted hover:text-ink">Other changes in these weeks</summary>
            <p className="mt-1 text-2xs leading-snug text-muted">{also}</p>
          </details>
        ) : null}
        <span className="mt-1 block max-w-xs"><RunTicks run={run} /></span>
        <details className="mt-1">
          <summary className="cursor-pointer text-2xs font-medium text-muted hover:text-ink">Each version</summary>
          <ul className="mt-1 flex flex-col gap-0.5">
            {run.map((c) => (
              <li key={`${c.date}-${c.label}`} className="text-2xs text-muted">
                <span className="tabular-nums text-ink">{shortDay(c.date)}</span> · {c.label} · {verdictWords(c)}
              </li>
            ))}
          </ul>
        </details>
      </span>
      {judged ? (
        <SpanBars c={judged} beforeLabel={`${count(judged.before?.days)} days before the first`} afterLabel={judged.stillGoing ? `last ${count(afterDays)} days` : `${count(afterDays)} days after the last`} />
      ) : (
        <span />
      )}
      <span className="flex flex-col gap-1">
        <span className={`inline-flex w-fit items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-semibold ring-1 ${TONE_CHIP[tone]}`}>
          {Icon ? <Icon size={12} /> : null}
          {judged ? `Together: ${verdictWords({ verdict: judged.verdict, readyOn: "" })}` : "Too close together"}
        </span>
        {judged?.alsoInside.length && !judged.alsoInside.every((l) => judged.sentence.includes(l)) ? (
          <span className="text-2xs leading-snug text-faint">Also in these weeks: {judged.alsoInside.join(", ")}</span>
        ) : null}
      </span>
    </li>
  );
}

const SUMMARY_ORDER: { v: string; words: (n: number) => string }[] = [
  { v: "up", words: (n) => `${n} went up` },
  { v: "down", words: (n) => `${n} went down` },
  { v: "no_detectable_change", words: (n) => `${n} made no clear change` },
  { v: "confounded", words: (n) => `${n} overlapped another change` },
  { v: "too_early", words: (n) => `${n} ${n === 1 ? "is" : "are"} too recent` },
  { v: "too_few_events", words: (n) => `${n} had too few people to tell` },
];

function summaryWords(changes: readonly LensChange[]): string {
  const parts = SUMMARY_ORDER.map(({ v, words }) => ({ n: changes.filter((c) => c.verdict === v).length, words })).filter((x) => x.n).map((x) => x.words(x.n));
  return `${changes.length} ${changes.length === 1 ? "change" : "changes"} in these days: ${listWords(parts)}.`;
}

export function ChangeList({ changes, apps, runs = [], showApp = false, limit = 8 }: { changes: readonly LensChange[]; apps: readonly AppRef[]; runs?: readonly LensRun[]; showApp?: boolean; limit?: number }) {
  const names = new Map(apps.map((a) => [a.productId, a.name]));
  if (!changes.length) {
    return (
      <p className="text-sm text-muted" data-change-list="empty">
        No changes in these days. New versions and price changes are read from Apple&apos;s sales report; agents add store-page, ads and in-app changes to the change log.
      </p>
    );
  }
  const grouped = groupChanges(changes);
  const waiting = grouped.flatMap((it) => ("one" in it && it.one.verdict === "too_early" ? [it.one] : []));
  const items = grouped.filter((it) => !("one" in it && it.one.verdict === "too_early"));
  const shown = items.slice(0, limit);
  const older = items.slice(limit);
  const row = (it: ChangeItem) =>
    "one" in it ? (
      <ChangeRow key={`${it.one.productId}-${it.one.kind}-${it.one.date}-${it.one.label}`} c={it.one} names={names} showApp={showApp} />
    ) : (
      <BunchRow key={`run-${it.many[0].productId}`} run={it.many} names={names} showApp={showApp} judged={judgedFor(it.many, runs)} />
    );
  return (
    <div data-change-list className="flex flex-col gap-2">
      <p className="text-sm text-ink" data-change-summary>{summaryWords(changes)}</p>
      {shown.length ? <ol className="flex flex-col">{shown.map(row)}</ol> : null}
      {waiting.length ? <WaitingTable items={waiting} names={names} showApp={showApp} /> : null}
      {older.length ? (
        <details className="group">
          <summary className="cursor-pointer py-2 text-xs font-medium text-muted hover:text-ink">{older.length} older {older.length === 1 ? "row" : "rows"}</summary>
          <ol className="flex flex-col">{older.map(row)}</ol>
        </details>
      ) : null}
      <p className="text-2xs text-faint">
        Same test as the change readouts: the 14 days before against up to 14 days after, a verdict only with 7 days after and 10 events, and &quot;up&quot; or &quot;down&quot; only when chance alone would rarely give that split.
      </p>
    </div>
  );
}

const H = 200;
const W = 600;
const BAR = 12;
const GAP = 5;

function stack(values: number[]): { y0: number; y1: number }[] {
  const total = values.reduce((a, b) => a + b, 0) || 1;
  const room = H - GAP * (values.length - 1);
  let y = 0;
  return values.map((v) => {
    const h = (v / total) * room;
    const seg = { y0: y, y1: y + h };
    y += h + GAP;
    return seg;
  });
}

const SOURCE_FILL: Record<string, string> = { search: "var(--viz-2)", browse: "var(--viz-3)", web: "var(--viz-4)", apps: "var(--viz-5)" };

function spread(centers: number[], gap: number, height: number): number[] {
  const out = [...centers];
  for (let i = 1; i < out.length; i++) out[i] = Math.max(out[i], out[i - 1] + gap);
  out[out.length - 1] = Math.min(out[out.length - 1], height - gap / 2);
  for (let i = out.length - 2; i >= 0; i--) out[i] = Math.min(out[i], out[i + 1] - gap);
  return out;
}

function impressionWords(rows: readonly LensSourceRow[]): string {
  const parts = rows.filter((r) => (r.id === "search" || r.id === "browse") && r.impressions).map((r) => `${count(r.impressions)} times in ${r.id === "search" ? "search" : "browsing"}`);
  return parts.length ? `. The App Store also showed the app ${listWords(parts)}` : "";
}

export function SourceSplit({ sources, adsInstalls = null }: { sources: LensSources; adsInstalls?: number | null }) {
  const full = sources.rows.some((r) => r.id === "browse" || r.id === "web" || r.id === "apps");
  const arrived = (r: LensSourceRow) => (full ? r.pageViews : r.impressions);
  const rateOf = (r: LensSourceRow) => {
    const x = share(r.downloads, arrived(r));
    return x != null && x > 1 ? null : x;
  };
  const rows = sources.rows.filter((r) => arrived(r) != null && r.downloads != null);
  const views = rows.reduce((a, r) => a + (arrived(r) ?? 0), 0);
  const downloads = rows.reduce((a, r) => a + (r.downloads ?? 0), 0);
  if (rows.length < 2 || !views || !downloads) return <p className="text-sm text-muted">Apple has not split this app&apos;s views by where they came from yet.</p>;
  const left = stack(rows.map((r) => arrived(r) ?? 0));
  const right = stack(rows.map((r) => r.downloads ?? 0));
  const fill = (i: number) => SOURCE_FILL[rows[i].id] ?? (full ? "var(--faint)" : PEOPLE_SOFT);
  const name = (id: string) => (full && id === "other" ? "Not known" : sourceWords(id));
  const mid = W / 2;
  const leftAt = spread(left.map((a) => (a.y0 + a.y1) / 2), 32, H);
  const rightAt = spread(right.map((b) => (b.y0 + b.y1) / 2), 32, H);
  const thick = rows.map((_, i) => (left[i].y1 - left[i].y0 + right[i].y1 - right[i].y0) / 2 >= 20);
  if (full) {
    return (
      <div className="flex flex-col gap-3" data-source-split="full">
        <div className="flex justify-between text-2xs font-medium uppercase tracking-wide text-faint">
          <span>Opened the store page</span>
          <span>Downloaded</span>
        </div>
        <div className="relative" style={{ height: H }}>
          <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="absolute inset-0 h-full w-full" aria-hidden>
            {rows.map((r, i) => {
              const a = left[i];
              const b = right[i];
              const d = `M ${BAR} ${a.y0} C ${mid} ${a.y0} ${mid} ${b.y0} ${W - BAR} ${b.y0} L ${W - BAR} ${b.y1} C ${mid} ${b.y1} ${mid} ${a.y1} ${BAR} ${a.y1} Z`;
              return (
                <g key={r.id}>
                  <path d={d} fill={fill(i)} opacity={0.22} />
                  {a.y1 - a.y0 > 0.5 ? <rect x={0} y={a.y0} width={BAR} height={a.y1 - a.y0} rx={3} fill={fill(i)} /> : null}
                  {b.y1 - b.y0 > 0.5 ? <rect x={W - BAR} y={b.y0} width={BAR} height={b.y1 - b.y0} rx={3} fill={fill(i)} /> : null}
                </g>
              );
            })}
          </svg>
          {rows.map((r, i) => {
            const rate = rateOf(r);
            if (!thick[i] || rate == null) return null;
            const y = ((left[i].y0 + left[i].y1) / 2 + (right[i].y0 + right[i].y1) / 2) / 2;
            return (
              <span
                key={r.id}
                className="absolute -translate-x-1/2 -translate-y-1/2 whitespace-nowrap rounded-pill bg-panel px-2 py-0.5 text-xs font-semibold tabular-nums text-ink shadow-sm ring-1 ring-hair"
                style={{ left: "50%", top: `${(y / H) * 100}%` }}
              >
                {name(r.id)}: {pct(rate)} downloaded
              </span>
            );
          })}
        </div>
        <ol className="flex flex-col">
          <li className="grid grid-cols-[minmax(0,1fr)_5.5rem_5.5rem_4.5rem] items-end gap-2 border-b border-hair pb-1 text-2xs text-faint">
            <span>Came from</span>
            <span className="text-right">Opened the page</span>
            <span className="text-right">Downloaded</span>
            <span className="text-right">per page visit</span>
          </li>
          {rows.map((r, i) => (
            <li key={r.id} className="grid grid-cols-[minmax(0,1fr)_5.5rem_5.5rem_4.5rem] items-center gap-2 border-b border-hair-2 py-1.5 text-sm last:border-0">
              <span className="flex min-w-0 items-center gap-2">
                <span className="h-2.5 w-2.5 shrink-0 rounded-sm" style={{ background: fill(i) }} aria-hidden />
                <span className="truncate text-ink">{name(r.id)}</span>
              </span>
              <span className="text-right tabular-nums text-ink">
                {count(arrived(r))} <span className="text-2xs text-faint">{pct(share(arrived(r), views))}</span>
              </span>
              <span className="text-right tabular-nums text-ink">
                {count(r.downloads)} <span className="text-2xs text-faint">{pct(share(r.downloads, downloads))}</span>
              </span>
              <span className="text-right tabular-nums text-muted">{pct(rateOf(r))}</span>
            </li>
          ))}
        </ol>
        <p className="text-2xs text-faint">
          {`Where the people who opened the store page came from, and where downloads came from. Search downloads also include taps straight from the results, without opening the page${impressionWords(sources.rows)}.`}
          {adsInstalls != null ? ` Apple Ads reported ${count(adsInstalls)} installs in the same days, re-downloads included.` : ""}
        </p>
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-3" data-source-split>
      <div className="hidden sm:grid sm:gap-x-4" style={{ gridTemplateColumns: "minmax(6rem,9rem) minmax(0,1fr) minmax(6rem,9rem)" }}>
        <span className="pb-1 text-2xs font-medium uppercase tracking-wide text-faint">{full ? "Opened the store page" : "Saw it"}</span>
        <span />
        <span className="pb-1 text-right text-2xs font-medium uppercase tracking-wide text-faint">Downloaded</span>
        <div className="relative" style={{ height: H }}>
          {rows.map((r, i) => (
            <span key={r.id} className="absolute right-0 flex w-full -translate-y-1/2 flex-col items-end text-right" style={{ top: `${(leftAt[i] / H) * 100}%` }}>
              <span className="text-xs font-medium text-ink">{name(r.id)}</span>
              <span className="text-2xs tabular-nums text-muted">
                {count(arrived(r))} · {pct(share(arrived(r), views))}
              </span>
            </span>
          ))}
        </div>
        <div className="relative" style={{ height: H }}>
          <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="absolute inset-0 h-full w-full" aria-hidden>
            {rows.map((r, i) => {
              const a = left[i];
              const b = right[i];
              const d = `M ${BAR} ${a.y0} C ${mid} ${a.y0} ${mid} ${b.y0} ${W - BAR} ${b.y0} L ${W - BAR} ${b.y1} C ${mid} ${b.y1} ${mid} ${a.y1} ${BAR} ${a.y1} Z`;
              return (
                <g key={r.id}>
                  <path d={d} fill={fill(i)} opacity={0.22} />
                  <rect x={0} y={a.y0} width={BAR} height={Math.max(2, a.y1 - a.y0)} rx={3} fill={fill(i)} />
                  <rect x={W - BAR} y={b.y0} width={BAR} height={Math.max(2, b.y1 - b.y0)} rx={3} fill={fill(i)} />
                </g>
              );
            })}
          </svg>
          {rows.map((r, i) => {
            if (!thick[i]) return null;
            const y = ((left[i].y0 + left[i].y1) / 2 + (right[i].y0 + right[i].y1) / 2) / 2;
            const rate = rateOf(r);
            return (
              <TooltipCard
                key={r.id}
                title={name(r.id)}
                rows={[
                  { label: "Saw it", value: count(r.impressions) },
                  ...(r.pageViews != null ? [{ label: "Opened the page", value: count(r.pageViews) }] : []),
                  ...(r.gets != null ? [{ label: "Tapped Get", value: count(r.gets) }] : []),
                  { label: "Downloaded", value: count(r.downloads) },
                ]}
                derived={{ label: "Downloaded", value: `${pct(rate)} of ${full ? "page visitors" : "viewers"}` }}
                trigger={
                  <span
                    tabIndex={0}
                    className="absolute -translate-x-1/2 -translate-y-1/2 cursor-default whitespace-nowrap rounded-pill bg-panel px-2 py-0.5 text-xs font-semibold tabular-nums text-ink shadow-sm ring-1 ring-hair outline-none focus-visible:ring-2 focus-visible:ring-work"
                    style={{ left: "50%", top: `${(y / H) * 100}%` }}
                  >
                    {pct(rate)} downloaded
                  </span>
                }
              />
            );
          })}
        </div>
        <div className="relative" style={{ height: H }}>
          {rows.map((r, i) => (
            <span key={r.id} className="absolute left-0 flex w-full -translate-y-1/2 flex-col text-left" style={{ top: `${(rightAt[i] / H) * 100}%` }}>
              <span className="text-xs font-medium tabular-nums text-ink">{count(r.downloads)}</span>
              <span className="text-2xs tabular-nums text-muted">
                {pct(share(r.downloads, downloads))} of downloads{thick[i] ? "" : ` · ${pct(rateOf(r))} of ${full ? "page visitors" : "viewers"}`}
              </span>
            </span>
          ))}
        </div>
      </div>
      <ul className="flex flex-col gap-2 sm:hidden">
        {rows.map((r, i) => (
          <li key={r.id} className="flex flex-col gap-1 rounded-xl border border-hair p-3">
            <span className="flex items-center gap-1.5 text-sm font-medium text-ink">
              <span className="h-2 w-2 rounded-sm" style={{ background: fill(i) }} aria-hidden />
              {name(r.id)}
            </span>
            <span className="text-xs tabular-nums text-muted">
              {count(arrived(r))} {full ? "opened the page" : "saw it"} ({pct(share(arrived(r), views))}) → {count(r.downloads)} downloaded ({pct(share(r.downloads, downloads))}) · {pct(rateOf(r))}
            </span>
          </li>
        ))}
      </ul>
      <p className="text-2xs text-faint">
        {full
          ? `Left: where the people who opened the store page came from. Right: where downloads came from. Search downloads also include taps straight from the results, without opening the page${impressionWords(sources.rows)}.`
          : "Left: where the people who saw the app came from. Right: where its downloads came from. A band that grows from left to right turns viewers into downloads better."}
        {adsInstalls != null ? ` Apple Ads reported ${count(adsInstalls)} installs in the same days, re-downloads included.` : ""}
      </p>
    </div>
  );
}

function stars(avg: number | null): string {
  return avg == null ? "" : avg.toFixed(1);
}

export function CountryBoard({ countries, ratings = null, limit = 8 }: { countries: LensCountries; ratings?: LensRatings | null; limit?: number }) {
  const rated = new Map((ratings?.byCountry ?? []).map((r) => [r.country.toUpperCase(), r]));
  const rows = countries.rows;
  if (!rows.length) return <p className="text-sm text-muted">No downloads or payments by country in these days.</p>;
  const shown = rows.slice(0, limit);
  const rest = rows.slice(limit);
  const other = rest.length
    ? {
        country: "",
        downloads: rest.reduce((a, r) => a + (r.downloads ?? 0), 0),
        paid: rest.reduce((a, r) => a + (r.paid ?? 0), 0),
        proceedsUsd: rest.some((r) => r.proceedsUsd != null) ? rest.reduce((a, r) => a + (r.proceedsUsd ?? 0), 0) : null,
      }
    : null;
  const all = other ? [...shown, other] : shown;
  const maxD = Math.max(...all.map((r) => r.downloads ?? 0), 1);
  const maxP = Math.max(...all.map((r) => r.paid ?? 0), 1);
  const money = rows.some((r) => r.proceedsUsd != null && r.proceedsUsd !== 0);
  const cols = money
    ? "grid-cols-[minmax(0,1fr)_3.5rem_2.25rem_2.5rem_3rem] sm:grid-cols-[minmax(7rem,1.1fr)_minmax(0,1.3fr)_minmax(0,1fr)_3.5rem_4rem]"
    : "grid-cols-[minmax(0,1fr)_3.5rem_2.25rem_2.5rem] sm:grid-cols-[minmax(7rem,1.1fr)_minmax(0,1.3fr)_minmax(0,1fr)_3.5rem]";
  const line = (r: (typeof all)[number], label: ReactNode, key: string) => (
    <li key={key} className={`grid items-center gap-2 border-b border-hair-2 py-1.5 last:border-0 sm:gap-3 ${cols}`}>
      {label}
      <span className="flex items-center justify-end gap-2">
        <span className="hidden h-2 flex-1 rounded-pill bg-soft-2 sm:block">
          <span className="block h-full rounded-pill" style={{ width: `${Math.max(2, ((r.downloads ?? 0) / maxD) * 100)}%`, background: PEOPLE }} />
        </span>
        <span className="w-10 text-right text-xs tabular-nums text-ink">{count(r.downloads)}</span>
      </span>
      <span className="flex items-center justify-end gap-2">
        <span className="hidden h-2 flex-1 rounded-pill bg-soft-2 sm:block">
          {r.paid ? <span className="block h-full rounded-pill" style={{ width: `${Math.max(4, ((r.paid ?? 0) / maxP) * 100)}%`, background: MONEY }} /> : null}
        </span>
        <span className="w-8 text-right text-xs tabular-nums text-ink">{count(r.paid)}</span>
      </span>
      <span className="text-right text-xs tabular-nums text-muted">{r.downloads ? oneDecimal(((r.paid ?? 0) / r.downloads) * 100) : "—"}</span>
      {money ? <span className="text-right text-xs tabular-nums text-muted">{dollars(r.proceedsUsd)}</span> : null}
    </li>
  );
  return (
    <div className="flex flex-col gap-2" data-country-board>
      <div className={`grid items-end gap-2 border-b border-hair pb-1.5 text-2xs text-faint sm:gap-3 ${cols}`}>
        <span>Country</span>
        <span className="flex items-center justify-end gap-1.5 sm:justify-start"><span className="h-2 w-2 rounded-sm" style={{ background: PEOPLE }} aria-hidden />Downloads</span>
        <span className="flex items-center justify-end gap-1.5 sm:justify-start"><span className="h-2 w-2 rounded-sm" style={{ background: MONEY }} aria-hidden />Paid</span>
        <span className="text-right">per 100</span>
        {money ? <span className="text-right">Proceeds</span> : null}
      </div>
      <ol className="flex flex-col">
        {shown.map((r) =>
          line(
            r,
            <span className="flex min-w-0 items-center gap-2 text-sm">
              <span className="hidden w-7 shrink-0 rounded bg-soft-2 py-0.5 text-center font-mono text-2xs text-muted sm:inline-block">{r.country}</span>
              <span className="flex min-w-0 flex-col">
                <span className="truncate text-ink">{countryName(r.country)}</span>
                {rated.get(r.country.toUpperCase())?.count ? (
                  <span className="text-2xs tabular-nums text-faint" title={`Store rating in ${countryName(r.country)}`}>
                    ★ {stars(rated.get(r.country.toUpperCase())?.average ?? null)} ({count(rated.get(r.country.toUpperCase())?.count)})
                  </span>
                ) : null}
              </span>
            </span>,
            r.country,
          ),
        )}
        {other ? line(other, <span className="text-sm text-muted">{rest.length} other {rest.length === 1 ? "country" : "countries"}</span>, "other") : null}
      </ol>
      <p className="text-2xs text-faint">
        All countries: {count(countries.total.downloads)} new downloads, {count(countries.total.paid)} paid{countries.total.proceedsUsd != null ? `, ${dollars(countries.total.proceedsUsd)} proceeds` : ""}. &quot;Per 100&quot; is paid per 100 new downloads; payments include renewals. Exact, from Apple&apos;s sales report.
        {ratings ? ` ★ is the store rating in that country, with how many people rated, on ${shortDay(ratings.date)}.` : ""}
      </p>
    </div>
  );
}

function returnTone(r: number | null): string {
  if (r == null) return "text-muted";
  return r >= 1 ? "text-good" : "text-crit";
}

export function AdsPayback({ ads, apps, showApp = false }: { ads: LensAds; apps: readonly AppRef[]; showApp?: boolean }) {
  const names = new Map(apps.map((a) => [a.productId, a.name]));
  if (!ads.rows.length) return <p className="text-sm text-muted">No ad spend in these days.</p>;
  const max = Math.max(...ads.rows.flatMap((r) => [r.spendUsd ?? 0, r.estProceedsUsd ?? 0]), 1);
  const t = ads.total;
  return (
    <div className="flex flex-col gap-3" data-ads-payback>
      <div className="flex flex-wrap items-end gap-x-8 gap-y-2">
        <span className="flex flex-col">
          <span className={`text-3xl font-semibold tracking-tight tabular-nums ${returnTone(t.returnPerDollar)}`}>{t.returnPerDollar != null ? `$${t.returnPerDollar.toFixed(2)}` : "—"}</span>
          <span className="text-xs text-muted">back for each $1 of ads, where it can be estimated</span>
        </span>
        <span className="flex flex-col">
          <span className="text-lg font-semibold tabular-nums text-ink">{dollars(t.spendUsd)}</span>
          <span className="text-xs text-muted">spent · {count(t.installs)} installs</span>
        </span>
        <span className="flex flex-col">
          <span className="text-lg font-semibold tabular-nums text-ink">{dollars(t.estProceedsUsd)}</span>
          <span className="text-xs text-muted">estimated back</span>
        </span>
      </div>
      <ol className="flex flex-col">
        {ads.rows.map((r) => (
          <li key={`${r.productId}-${r.campaign}`} className="grid grid-cols-1 gap-x-4 gap-y-1.5 border-b border-hair-2 py-2.5 last:border-0 md:grid-cols-[minmax(9rem,1fr)_minmax(0,1.6fr)_8rem] md:items-center">
            <span className="flex min-w-0 flex-col">
              <span className="flex flex-wrap items-center gap-x-2 text-sm">
                {showApp ? <AppTag productId={r.productId} names={names} /> : null}
                <span className="font-medium text-ink">{r.country ? countryName(r.country) : r.campaign}</span>
              </span>
              <span className="text-2xs tabular-nums text-faint">
                {count(r.installs)} installs{r.spendUsd != null && r.installs ? ` · $${(r.spendUsd / r.installs).toFixed(2)} each` : ""}
                {r.paidPer100Downloads != null ? ` · ${oneDecimal(r.paidPer100Downloads)} paid per 100 downloads here` : ""}
              </span>
            </span>
            <span className="flex flex-col gap-1">
              {[
                { label: "Spent", v: r.spendUsd, fill: "var(--faint)" },
                { label: "Back", v: r.estProceedsUsd, fill: MONEY },
              ].map((b) => (
                <span key={b.label} className="grid items-center gap-2" style={{ gridTemplateColumns: "3rem minmax(0,1fr) 3.5rem" }}>
                  <span className="text-2xs text-faint">{b.label}</span>
                  <span className="block h-2 rounded-pill bg-soft-2">
                    {b.v != null ? <span className="block h-full rounded-pill" style={{ width: `${Math.max(2, (b.v / max) * 100)}%`, background: b.fill }} /> : null}
                  </span>
                  <span className="text-right text-xs tabular-nums text-ink">{dollars(b.v)}</span>
                </span>
              ))}
            </span>
            <span className="flex flex-col md:items-end">
              <span className={`text-lg font-semibold tabular-nums ${returnTone(r.returnPerDollar)}`}>{r.returnPerDollar != null ? `$${r.returnPerDollar.toFixed(2)}` : "—"}</span>
              <span className="text-2xs leading-snug text-faint md:text-right">{r.returnPerDollar != null ? "back per $1" : (r.country ? r.whyNot.replace(new RegExp(`\\b${r.country}\\b`), countryName(r.country)) : r.whyNot) || "can't estimate yet"}</span>
            </span>
          </li>
        ))}
      </ol>
      <p className="text-2xs text-faint">
        &quot;Back&quot; assumes people who came from an ad pay as often, and as much, as everyone else who downloaded in that country. Apple counts re-downloads as ad installs too. Spend and installs come from the ads report; payments from Apple&apos;s sales report.
      </p>
    </div>
  );
}

export function RatingsCard({ ratings, limit = 6 }: { ratings: LensRatings; limit?: number }) {
  const readable = addDays(ratings.since, 28);
  const latest = ratings.daily.length >= 8 ? ratings.daily[ratings.daily.length - 1] : null;
  const weekAgo = latest ? ratings.daily[ratings.daily.length - 8] : null;
  const newThisWeek = latest?.count != null && weekAgo?.count != null ? latest.count - weekAgo.count : null;
  const half = ratings.average != null ? Math.round(ratings.average * 2) / 2 : null;
  return (
    <div className="flex flex-col gap-3" data-ratings-card>
      <div className="flex flex-wrap items-end gap-x-6 gap-y-2">
        <span className="flex items-baseline gap-2">
          <span className="text-3xl font-semibold tracking-tight tabular-nums text-ink">{ratings.average != null ? ratings.average.toFixed(1) : "—"}</span>
          <span className="text-lg tracking-wide text-seam" aria-label={`${stars(ratings.average)} out of 5`}>
            {half != null ? "★".repeat(Math.floor(half)) + (half % 1 ? "½" : "") : ""}
          </span>
        </span>
        <span className="text-sm text-muted">
          from {count(ratings.count)} {ratings.count === 1 ? "rating" : "ratings"} on {shortDay(ratings.date)}
          {newThisWeek != null ? ` · ${newThisWeek >= 0 ? "+" : ""}${count(newThisWeek)} this week` : ""}
        </span>
      </div>
      {ratings.byCountry.length ? (
        <ol className="flex flex-col">
          {ratings.byCountry.slice(0, limit).map((r) => (
            <li key={r.country} className="flex items-center justify-between gap-3 border-b border-hair-2 py-1.5 text-sm last:border-0">
              <span className="truncate text-ink">{countryName(r.country)}</span>
              <span className="shrink-0 tabular-nums text-muted">
                <span className="text-seam">★</span> {stars(r.average)} <span className="text-2xs text-faint">({count(r.count)})</span>
              </span>
            </li>
          ))}
        </ol>
      ) : null}
      <p className="text-2xs text-faint">
        Collected every day since {shortDay(ratings.since)}. When a country&apos;s rating changes, that change is judged on that country&apos;s downloads like any other change (see &quot;What changed, and what could be read&quot;); the first readings come 7 days after a change, and a fair picture from {shortDay(readable)}.
      </p>
    </div>
  );
}

function Step({ value, label, sub, tone = "ink" }: { value: number | null; label: string; sub?: string; tone?: "ink" | "people" }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 rounded-xl border border-hair bg-panel px-3 py-2.5">
      <span className={`text-xl font-semibold tracking-tight tabular-nums ${tone === "people" ? "text-work" : "text-ink"}`}>{count(value)}</span>
      <span className="text-xs leading-snug text-muted">{label}</span>
      {sub ? <span className="text-2xs leading-snug text-faint">{sub}</span> : null}
    </div>
  );
}

function Arrow({ rate }: { rate: number | null }) {
  return (
    <span className="flex items-center justify-center gap-1 text-faint" aria-hidden={rate == null}>
      <span className="hidden text-lg md:inline">→</span>
      {rate != null ? <span className="rounded-pill bg-soft-2 px-2 py-0.5 text-2xs font-semibold tabular-nums text-ink">{pct(rate)}</span> : null}
    </span>
  );
}

export function WebFunnel({ web }: { web: LensWeb }) {
  const hasGoogle = web.googleImpressions != null || web.googleClicks != null || web.siteVisits != null;
  const hasStore = web.storePageViewsFromWeb != null || web.downloadsFromWeb != null;
  if (!hasGoogle && !hasStore) return <p className="text-sm text-muted">{web.note || "No website numbers for this app yet."}</p>;
  const site = web.sites.length ? web.sites.join(", ") : "your site";
  return (
    <div className="flex flex-col gap-4" data-web-funnel>
      {hasGoogle ? (
        <div className="flex flex-col gap-2">
          <span className="text-2xs font-medium uppercase tracking-wide text-faint">On Google and {site}</span>
          <div className="grid grid-cols-1 items-center gap-2 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)_auto_minmax(0,1fr)]">
            <Step value={web.googleImpressions} label="Saw it in Google results" />
            <Arrow rate={share(web.googleClicks, web.googleImpressions)} />
            <Step value={web.googleClicks} label={`Clicked through to ${site}`} />
            <span className="hidden text-center text-faint md:block" aria-hidden>·</span>
            <Step value={web.siteVisits} label="Visits to the site" sub="from every source, not only Google" />
          </div>
        </div>
      ) : null}
      {hasStore ? (
        <div className="flex flex-col gap-2">
          <span className="text-2xs font-medium uppercase tracking-wide text-faint">In the App Store, coming from any website</span>
          <div className="grid grid-cols-1 items-center gap-2 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)]">
            <Step value={web.storePageViewsFromWeb} label="Opened the App Store page from a website" tone="people" />
            <Arrow rate={share(web.downloadsFromWeb, web.storePageViewsFromWeb)} />
            <Step value={web.downloadsFromWeb} label="Downloaded after coming from a website" tone="people" />
          </div>
        </div>
      ) : null}
      <p className="text-2xs text-faint">
        Google and site numbers are for {site}. The App Store counts people who arrived from any website, not only yours, and only those who share data with developers.
        {web.note ? ` ${web.note}` : ""}
      </p>
    </div>
  );
}

export function SubscriptionsCard({ subs }: { subs: LensSubscriptions }) {
  const days = subs.daily.filter((d) => d.paying != null || d.trials != null);
  const max = Math.max(...days.map((d) => (d.paying ?? 0) + (d.trials ?? 0)), 1);
  const first = days[0];
  const e = subs.events;
  const rows: { label: string; v: number | null }[] = e
    ? [
        { label: "Started a free trial", v: e.trialStarts },
        { label: "Trial turned paid", v: e.trialConverted },
        { label: "Started paying right away", v: e.paidStarts },
        { label: "Renewed", v: e.renewals },
        { label: "Cancelled", v: e.cancels },
        { label: "Refunded", v: e.refunds },
        { label: "Came back", v: e.cameBack },
      ]
    : [];
  return (
    <div className="flex flex-col gap-3" data-subscriptions-card>
      <div className="flex flex-wrap items-end gap-x-8 gap-y-2">
        <span className="flex flex-col">
          <span className="text-3xl font-semibold tracking-tight tabular-nums text-ink">{count(subs.paying)}</span>
          <span className="text-xs text-muted">paying now</span>
        </span>
        <span className="flex flex-col">
          <span className="text-lg font-semibold tabular-nums text-ink">{count(subs.trials)}</span>
          <span className="text-xs text-muted">on a free trial</span>
        </span>
        <span className="text-xs text-faint">Apple&apos;s count on {shortDay(subs.date)}</span>
      </div>
      {days.length >= 2 ? (
        <div className="flex flex-col gap-1">
          <div className="flex h-16 items-end gap-px border-b border-hair-2" role="img" aria-label={`Paying subscribers from ${shortDay(days[0].date)} to ${shortDay(days[days.length - 1].date)}`}>
            {days.map((d) => (
              <span key={d.date} className="flex h-full flex-1 flex-col justify-end" title={`${shortDay(d.date)}: ${count(d.paying)} paying, ${count(d.trials)} on a trial`}>
                {d.trials ? <span className="block w-full rounded-t-sm" style={{ height: `${(d.trials / max) * 100}%`, background: MONEY, opacity: 0.35 }} /> : null}
                {d.paying ? <span className="block w-full" style={{ height: `${(d.paying / max) * 100}%`, background: MONEY }} /> : null}
              </span>
            ))}
          </div>
          <span className="flex justify-between text-2xs text-faint">
            <span>{first ? shortDay(first.date) : ""}</span>
            <span className="flex items-center gap-3">
              <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-sm" style={{ background: MONEY }} aria-hidden />paying</span>
              <span className="inline-flex items-center gap-1"><span className="h-2 w-2 rounded-sm" style={{ background: MONEY, opacity: 0.35 }} aria-hidden />free trial</span>
            </span>
            <span>{shortDay(days[days.length - 1].date)}</span>
          </span>
        </div>
      ) : null}
      {e ? (
        <div className="flex flex-col gap-1">
          <span className="text-2xs font-medium uppercase tracking-wide text-faint">{shortDay(e.windowStart)} – {shortDay(e.windowEnd)}</span>
          <ol className="flex flex-col">
            {rows.map((r) => (
              <li key={r.label} className="flex items-center justify-between border-b border-hair-2 py-1 text-sm last:border-0">
                <span className="text-muted">{r.label}</span>
                <span className="tabular-nums text-ink">{count(r.v)}</span>
              </li>
            ))}
          </ol>
        </div>
      ) : (
        <p className="text-xs text-muted">{subs.eventsWhyNot || "Trial conversions and cancellations show here once Apple's subscription event report has rows."}</p>
      )}
    </div>
  );
}

function windowWords(lens: FunnelLens): string {
  return lens.windowStart && lens.windowEnd ? `${shortDay(lens.windowStart)} – ${shortDay(lens.windowEnd)}` : "";
}

export function AppLens({ app, lens }: { app: GrowthApp; lens: FunnelLens }) {
  const apps = [{ productId: app.productId, name: app.name }];
  const ads = app.kpis.ad_conversions;
  const adsInstalls = ads?.value != null && ads.windowStart === lens.windowStart && ads.windowEnd === lens.windowEnd ? ads.value : null;
  const days = windowWords(lens);
  return (
    <div className="flex flex-col gap-4" data-app-lens>
      <Panel title="Every day, every step" subtitle={`How many saw ${app.name}, downloaded it and paid, day by day, with each change marked where it happened.`}>
        <DayTimeline daily={lens.daily} changes={lens.changes} apps={apps} runs={lens.runs} />
      </Panel>
      <Panel title="What changed, and what could be read" subtitle="Newest first. Versions and prices come from Apple's sales report; other changes from the change log agents keep. A downloads reading is only as good as that log: an ads change nobody wrote down (like the Nov 6 Germany pause) is not seen, and listing, web-page and social lines are not read.">
        {lens.readable && <p className="mb-3 text-sm text-muted" data-readable>{lens.readable}</p>}
        <ChangeList changes={lens.changes} apps={apps} runs={lens.runs} limit={6} />
      </Panel>
      {lens.ads?.rows.length ? (
        <Panel title="Do the ads pay back?" subtitle={`Ad spend against what people in the same country paid${days ? `, ${days}` : ""}.`}>
          <AdsPayback ads={lens.ads} apps={apps} />
        </Panel>
      ) : null}
      {lens.sources ? (
        <Panel title="Where do people come from?" subtitle={`Apple's split of views and downloads${days ? `, ${days}` : ""}.`}>
          <SourceSplit sources={lens.sources} adsInstalls={adsInstalls} />
        </Panel>
      ) : null}
      {lens.web ? (
        <Panel title="From websites to the App Store" subtitle={`Google, the app's own site, and what the App Store saw arrive from websites${days ? `, ${days}` : ""}.`}>
          <WebFunnel web={lens.web} />
        </Panel>
      ) : null}
      {lens.countries || lens.ratings || lens.subscriptions ? (
        <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(16rem,1fr)]">
          {lens.countries ? (
            <Panel title="Which countries download and pay?" subtitle={`New downloads and payments by country${days ? `, ${days}` : ""}.`}>
              <CountryBoard countries={lens.countries} ratings={lens.ratings} />
            </Panel>
          ) : null}
          <div className="flex flex-col gap-4">
            {lens.subscriptions ? (
              <Panel title="Monthly plans" subtitle="Who pays now, who is on a trial, and what changed.">
                <SubscriptionsCard subs={lens.subscriptions} />
              </Panel>
            ) : null}
            {lens.ratings ? (
              <Panel title="Public ratings" subtitle="What people say on the App Store, country by country.">
                <RatingsCard ratings={lens.ratings} />
              </Panel>
            ) : null}
          </div>
        </div>
      ) : null}
    </div>
  );
}
