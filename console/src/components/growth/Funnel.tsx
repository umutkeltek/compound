import Link from "next/link";
import type { CSSProperties, ReactNode } from "react";

import { AppGlyph } from "@/components/growth/GrowthKit";
import { FunnelFlow, ToneGlyph, appFlowColumns, portfolioFlowColumns, privateAppCount } from "@/components/growth/FunnelFlow";
import { ArrowDownIcon, ArrowUpIcon } from "@/components/kit/icons";
import { TooltipCard } from "@/components/kit/TooltipCard";
import {
  boardColumns,
  entryFor,
  isDark,
  leakBasisWords,
  leakTitle,
  modelWords,
  percent,
  stepKey,
  stepName,
  stepPeople,
  transitionWords,
  worthWords,
  type FunnelBoard,
  type FunnelBoardEntry,
  type FunnelTransition,
} from "@/lib/funnel";
import { dateRange, formatKpi, funnelPeriods, kpiPeriod, shortDate, type FunnelStep, type GrowthApp, type SeriesPoint } from "@/lib/growth";
import { adsHref, appHref } from "@/lib/links";

const MONEY_STEPS = new Set(["paid", "first_payment", "renewed", "trial"]);

function count(n: number | null | undefined): string {
  return n == null ? "—" : Math.round(n).toLocaleString("en-US");
}

export function boardWindow(board: FunnelBoard): string {
  return dateRange(board.windowStart, board.windowEnd);
}

export const FULL_FUNNEL_NEEDS_NEWER_DATA =
  "The full funnel, with the share of people who move from one step to the next, needs the newer growth data. Until it arrives, each step shows its own count.";

export function NeedsNewerData() {
  return (
    <p className="rounded-xl border border-dashed border-hair bg-page px-4 py-3 text-sm text-muted" data-funnel-fallback>
      {FULL_FUNNEL_NEEDS_NEWER_DATA}
    </p>
  );
}

function DarkChip({ children = "not measured" }: { children?: ReactNode }) {
  return (
    <span className="inline-flex items-center rounded-md border border-dashed border-faint px-1.5 py-0.5 text-2xs text-faint" data-dark-step>
      {children}
    </span>
  );
}

type FlowStep = { id: string; name: string; value: number | null; dark: boolean; into: FunnelTransition | null };

export function portfolioSteps(all: FunnelBoardEntry, apps: readonly GrowthApp[], boardIds: ReadonlySet<string>): FlowStep[] {
  const first = all.transitions[0];
  if (!first) return [];
  const measured = new Map<string, FlowStep>();
  measured.set(stepKey(first.from), { id: first.from, name: stepName(first.from), value: first.nFrom, dark: false, into: null });
  for (const t of all.transitions) measured.set(stepKey(t.to), { id: t.to, name: stepName(t.to), value: t.nTo, dark: false, into: t });
  const onBoard = apps.filter((a) => boardIds.has(a.productId) && a.funnel.length);
  const template = onBoard[0]?.funnel ?? [];
  const order = template.map((s) => stepKey(s.id));
  if (!template.length || [...measured.keys()].some((k) => !order.includes(k))) return [...measured.values()];
  const lastMeasured = Math.max(...[...measured.keys()].map((k) => order.indexOf(k)));
  const out: FlowStep[] = [];
  let dark: string[] = [];
  const flushDark = () => {
    if (dark.length) out.push({ id: `dark-${out.length}`, name: dark.join(" · "), value: null, dark: true, into: null });
    dark = [];
  };
  template.forEach((step, i) => {
    const key = stepKey(step.id);
    const hit = measured.get(key);
    if (hit) {
      flushDark();
      out.push(hit);
      return;
    }
    if (!out.length || i > lastMeasured) return;
    const darkEverywhere = onBoard.every((a) => {
      const own = a.funnel.find((s) => stepKey(s.id) === key);
      return !own || isDark(own);
    });
    if (darkEverywhere) dark.push(stepName(step.id, step.label));
  });
  return out;
}

export function PortfolioFunnel({ board, apps }: { board: FunnelBoard; apps: readonly GrowthApp[] }) {
  const all = board.all;
  if (!all || !all.transitions.length) {
    return (
      <p className="text-sm text-muted" data-funnel-fallback>
        The all-apps funnel needs the newer growth data. Each app&apos;s own funnel is on the board below.
      </p>
    );
  }
  const steps = portfolioSteps(all, apps, new Set(board.apps.map((a) => a.productId)));
  const hasPageCaveat = all.transitions.some((t) => stepKey(t.from) === "page" && stepKey(t.to) === "download");
  return (
    <div data-portfolio-funnel>
      <FunnelFlow
        id="flow-all"
        cols={portfolioFlowColumns(steps, privateAppCount(apps))}
        caption={hasPageCaveat ? <span className="max-w-md text-2xs text-faint">Some people download straight from search without opening the page, so &quot;downloaded&quot; can look better than it is.</span> : null}
      />
    </div>
  );
}

function trackMax(board: FunnelBoard, ids: readonly string[]): number {
  let max = Math.max(0, ...ids.map((id) => board.middle[id] ?? 0));
  for (const entry of board.apps) {
    const t = entry.transitions.find((x) => ids.includes(x.id));
    if (t?.rate != null && t.judgeable) max = Math.max(max, t.rate);
    if (t?.middle != null) max = Math.max(max, t.middle);
  }
  return Math.min(1, Math.max(max * 1.1, 0.01));
}

const GAUGE_FILL: Record<string, string> = {
  good: "var(--good-fg)",
  bad: "var(--crit-fg)",
  neutral: "color-mix(in srgb, var(--viz-2) 45%, var(--soft-2))",
};

function Gauge({ t, max, leak, freeByDesign, column }: { t: FunnelTransition | undefined; max: number; leak: boolean; freeByDesign: boolean; column: { to: string } }) {
  if (!t) {
    return (
      <div className="px-2.5 py-2">
        {freeByDesign || MONEY_STEPS.has(stepKey(column.to)) ? <DarkChip>no paid step</DarkChip> : <DarkChip />}
      </div>
    );
  }
  if (!t.judgeable || t.rate == null) {
    return (
      <div className="flex flex-col gap-1.5 px-2.5 py-2">
        <span className="text-md font-semibold leading-none text-faint">—</span>
        <span className="hatch block h-1.5 w-full rounded-pill bg-soft-2 text-faint" aria-hidden />
        <span className="text-2xs leading-tight text-faint tabular-nums">{t.comparisonNote || `${count(t.nTo)} of ${count(t.nFrom)} · too few to judge`}</span>
      </div>
    );
  }
  const at = Math.min(100, (t.rate / max) * 100);
  const mid = t.middle != null ? Math.min(100, (t.middle / max) * 100) : null;
  const was = t.tone === "bad" && t.previousRate != null ? ` · was ${percent(t.previousRate)}` : leak && t.middle != null ? ` · middle ${percent(t.middle)}` : "";
  return (
    <div
      className={`flex flex-col gap-1.5 rounded-xl px-2.5 py-2 ${leak ? "bg-crit-soft ring-1 ring-crit-line" : ""}`}
      title={`${transitionWords(t)}${t.middle != null ? `. Your apps' middle: ${percent(t.middle)}` : ""}`}
    >
      <span className="flex items-center gap-1">
        <span className="text-md font-semibold leading-none tabular-nums text-ink">{percent(t.rate)}</span>
        <ToneGlyph tone={t.tone} />
      </span>
      <span className="relative block h-1.5 w-full rounded-pill bg-soft-2" aria-hidden>
        <span className="absolute inset-y-0 left-0 rounded-pill" style={{ width: `${Math.max(3, at)}%`, background: GAUGE_FILL[t.tone] }} />
        {mid != null ? <span className="absolute -top-1 h-3.5 w-0.5 -translate-x-1/2 rounded-pill bg-ink" style={{ left: `${mid}%` }} /> : null}
      </span>
      <span className="text-2xs leading-tight text-faint tabular-nums">{t.comparisonNote || `${count(t.nTo)} of ${count(t.nFrom)}${was}`}</span>
    </div>
  );
}

function StepRow({ t, column, max, leak }: { t: FunnelTransition; column: { from: string; to: string }; max: number; leak: boolean }) {
  const judged = t.judgeable && t.rate != null;
  const at = judged ? Math.min(100, ((t.rate ?? 0) / max) * 100) : 0;
  const mid = t.middle != null ? Math.min(100, (t.middle / max) * 100) : null;
  const was = judged && t.tone === "bad" && t.previousRate != null ? ` · was ${percent(t.previousRate)}` : leak && t.middle != null ? ` · middle ${percent(t.middle)}` : "";
  return (
    <div className={`grid grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-3 gap-y-1 rounded-lg px-2 py-1.5 ${leak ? "bg-crit-soft ring-1 ring-crit-line" : ""}`} data-step-row>
      <span className="min-w-0 text-xs leading-snug">
        <span className="font-medium text-ink">{stepName(column.to)}</span>
        <span className="text-faint"> · of {stepPeople(column.from)}</span>
      </span>
      <span className={`flex items-center gap-1 text-sm font-semibold leading-none tabular-nums ${judged ? "text-ink" : "text-faint"}`}>
        {judged ? percent(t.rate) : "—"}
        {judged ? <ToneGlyph tone={t.tone} /> : null}
      </span>
      {judged ? (
        <span className="relative col-span-2 block h-1.5 w-full rounded-pill bg-soft-2" aria-hidden>
          <span className="absolute inset-y-0 left-0 rounded-pill" style={{ width: `${Math.max(3, at)}%`, background: GAUGE_FILL[t.tone] }} />
          {mid != null ? <span className="absolute -top-1 h-3.5 w-0.5 -translate-x-1/2 rounded-pill bg-ink" style={{ left: `${mid}%` }} /> : null}
        </span>
      ) : (
        <span className="hatch col-span-2 block h-1.5 w-full rounded-pill bg-soft-2 text-faint" aria-hidden />
      )}
      <span className="col-span-2 text-2xs leading-tight text-faint tabular-nums">
        {t.comparisonNote || `${count(t.nTo)} of ${count(t.nFrom)}${judged ? was : " · too few to judge"}`}
      </span>
    </div>
  );
}

function LeakChip({ entry }: { entry: FunnelBoardEntry }) {
  const leak = entry.biggestLeak;
  if (!leak) return <span className="text-xs text-faint">No step clearly behind</span>;
  const t = entry.transitions.find((x) => x.id === leak.transitionId);
  return (
    <TooltipCard
      title={t ? leakTitle(t, leak.kind) : stepName(leak.transitionId)}
      align="end"
      trigger={
        <span tabIndex={0} className="inline-flex shrink-0 cursor-default items-center gap-1 whitespace-nowrap rounded-md bg-crit-soft px-1.5 py-0.5 text-xs font-semibold text-crit outline-none focus-visible:ring-2 focus-visible:ring-work">
          <ArrowDownIcon size={12} />
          {t ? leakTitle(t, leak.kind) : stepName(leak.transitionId)}
        </span>
      }
    >
      <div className="flex flex-col gap-1.5">
        <div className="font-semibold leading-snug text-ink">{t ? leakTitle(t, leak.kind) : stepName(leak.transitionId)}</div>
        <p className="leading-snug text-muted">{leak.sentence}</p>
      </div>
    </TooltipCard>
  );
}

function Worth({ entry, inline = false }: { entry: FunnelBoardEntry; inline?: boolean }) {
  const w = worthWords(entry.worth);
  const extra = entry.worth?.usdMonth != null && entry.worth.downloadsMonth != null ? ` · +${Math.round(entry.worth.downloadsMonth).toLocaleString("en-US")} downloads` : "";
  const basis = leakBasisWords(entry.biggestLeak);
  if (inline) {
    if (!w) return null;
    return (
      <span className="text-sm text-muted">
        Worth fixing: <span className="font-semibold tabular-nums text-ink">{w.value}</span> {w.unit}{extra}{basis ? `, ${basis}` : ""}
      </span>
    );
  }
  return (
    <div className="flex flex-col items-end gap-1 text-right">
      <LeakChip entry={entry} />
      {w ? (
        <>
          <span className="text-xl font-semibold leading-tight tracking-tight text-ink">
            {w.value} <span className="text-xs font-normal tracking-normal text-muted">{w.unit}</span>
          </span>
          <span className="text-2xs leading-tight text-faint">{`${extra.replace(/^ · /, "")}${extra && basis ? ", " : ""}${basis}`}</span>
        </>
      ) : null}
    </div>
  );
}

function AppCell({ entry, app, rank, seen }: { entry: FunnelBoardEntry; app: GrowthApp | undefined; rank: number; seen: number | null }) {
  const name = app?.name ?? entry.name;
  const model = modelWords(entry.model);
  return (
    <span className="flex min-w-0 items-center gap-3">
      <span className="w-4 shrink-0 text-right text-xs tabular-nums text-faint">{rank}</span>
      <AppGlyph productId={entry.productId} name={name} />
      <span className="flex min-w-0 flex-col">
        <Link href={appHref(entry.productId)} className="font-semibold leading-snug text-ink hover:underline">{name}</Link>
        {model ? <span className="text-2xs leading-snug text-faint">{model}</span> : null}
        {seen != null ? <span className="text-2xs leading-snug text-faint tabular-nums">{count(seen)} saw it</span> : null}
      </span>
    </span>
  );
}

export function LeakBoard({ board, apps }: { board: FunnelBoard; apps: readonly GrowthApp[] }) {
  const byId = new Map(apps.map((a) => [a.productId, a]));
  const columns = boardColumns(board);
  const maxes = new Map(columns.map((c) => [c.id, trackMax(board, c.ids)]));
  const free = new Set(board.freeByDesign);
  const firstFrom = columns[0]?.from ?? "";
  const seenOf = (entry: FunnelBoardEntry) => entry.transitions.find((t) => t.from === firstFrom)?.nFrom ?? null;
  if (!board.apps.length) return <p className="text-sm text-muted">No app has enough visits to judge yet.</p>;
  const grid: CSSProperties = { gridTemplateColumns: `minmax(14rem, 1.5fr) repeat(${columns.length}, minmax(0, 1fr)) minmax(11rem, 1fr)` };
  const calm = board.apps.filter((entry) => !entry.biggestLeak);
  const card = (entry: FunnelBoardEntry, i: number) => {
    const freeApp = free.has(entry.productId);
    const rows = columns.map((c) => ({ c, t: entry.transitions.find((t) => c.ids.includes(t.id)) }));
    const dark = rows.filter((r) => !r.t && !MONEY_STEPS.has(stepKey(r.c.to))).map((r) => stepName(r.c.to));
    return (
      <li key={entry.productId} className="flex flex-col gap-2.5 rounded-xl border border-hair bg-panel p-3">
        <div className="flex items-start justify-between gap-3">
          <AppCell entry={entry} app={byId.get(entry.productId)} rank={i + 1} seen={seenOf(entry)} />
          <LeakChip entry={entry} />
        </div>
        <Worth entry={entry} inline />
        <div className="flex flex-col gap-1 border-t border-hair-2 pt-2">
          {rows.map(({ c, t }) =>
            t ? <StepRow key={c.id} t={t} column={c} max={maxes.get(c.id) ?? 1} leak={c.ids.includes(entry.biggestLeak?.transitionId ?? "")} /> : null,
          )}
        </div>
        {dark.length || freeApp ? (
          <p className="text-2xs leading-snug text-faint">
            {dark.length ? `Not measured yet: ${[...new Set(dark)].join(", ")}.` : ""}
            {dark.length && freeApp ? " " : ""}
            {freeApp ? "Free by design: no paid step." : ""}
          </p>
        ) : null}
      </li>
    );
  };
  return (
    <div data-leak-board>
      <div className="hidden md:block">
        <div className="grid items-end gap-2 border-b border-hair px-3 pb-2 text-xs text-faint" style={grid}>
          <span className="pl-7">App</span>
          {columns.map((c) => (
            <span key={c.id} className="flex flex-col px-2.5 leading-tight">
              <span className="font-medium text-muted">{stepName(c.to)}</span>
              <span className="text-2xs">share of {stepPeople(c.from)}</span>
            </span>
          ))}
          <span className="text-right">Biggest leak · worth fixing</span>
        </div>
        <ol className="flex flex-col">
          {board.apps.map((entry, i) => (
            <li key={entry.productId} className="grid items-center gap-2 rounded-xl border-b border-hair-2 px-3 py-2.5 transition-colors last:border-0 hover:bg-soft" style={grid}>
              <AppCell entry={entry} app={byId.get(entry.productId)} rank={i + 1} seen={seenOf(entry)} />
              {columns.map((c) => (
                <Gauge
                  key={c.id}
                  t={entry.transitions.find((t) => c.ids.includes(t.id))}
                  max={maxes.get(c.id) ?? 1}
                  leak={c.ids.includes(entry.biggestLeak?.transitionId ?? "")}
                  freeByDesign={free.has(entry.productId)}
                  column={c}
                />
              ))}
              <Worth entry={entry} />
            </li>
          ))}
        </ol>
      </div>
      <div className="flex flex-col gap-3 md:hidden">
        <ol className="flex flex-col gap-3">
          {board.apps.map((entry, i) => (entry.biggestLeak ? card(entry, i) : null))}
        </ol>
        {calm.length ? (
          <details className="rounded-xl border border-hair bg-panel">
            <summary className="cursor-pointer px-3 py-2.5 text-sm font-medium text-muted hover:text-ink">
              {calm.length} more {calm.length === 1 ? "app" : "apps"}: no step clearly behind
            </summary>
            <ol className="flex flex-col gap-3 px-3 pb-3">
              {board.apps.map((entry, i) => (entry.biggestLeak ? null : card(entry, i)))}
            </ol>
          </details>
        ) : null}
      </div>
    </div>
  );
}

export function FunnelLegend() {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted" data-funnel-legend>
      <span className="inline-flex items-center gap-1"><ArrowUpIcon size={12} className="text-good" />above your apps&apos; middle</span>
      <span className="inline-flex items-center gap-1"><ArrowDownIcon size={12} className="text-crit" />the leak: below the middle, or fell</span>
      <span className="inline-flex items-center gap-1.5"><span className="h-3 w-0.5 rounded-pill bg-ink" aria-hidden />your apps&apos; middle</span>
      <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-4 rounded-sm border border-dashed border-faint" aria-hidden />not measured yet</span>
    </div>
  );
}

function AppChips({ ids, apps }: { ids: readonly string[]; apps: readonly GrowthApp[] }) {
  const byId = new Map(apps.map((a) => [a.productId, a.name]));
  return (
    <>
      {ids.map((id, i) => {
        const name = byId.get(id) ?? id.replace(/^product:/, "");
        return (
          <Link key={id} href={appHref(id)} className="inline-flex items-center gap-1.5 rounded-pill border border-hair bg-panel py-0.5 pl-0.5 pr-2 text-xs font-medium text-ink hover:border-faint">
            <AppGlyph productId={id} name={name} size="sm" />
            {name}
            {i < ids.length - 1 ? <span className="sr-only">,</span> : null}
          </Link>
        );
      })}
    </>
  );
}

export function FoldedApps({ board, apps }: { board: FunnelBoard; apps: readonly GrowthApp[] }) {
  const few = board.tooFew;
  const free = board.freeByDesign.filter((id) => !board.apps.some((a) => a.productId === id));
  if (!few.length && !free.length) return null;
  return (
    <div className="flex flex-col gap-2.5 rounded-xl bg-soft px-3 py-3" data-funnel-folded>
      {few.length ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 text-xs font-medium text-ink">Too few visits to judge yet:</span>
          <AppChips ids={few} apps={apps} />
          <span className="ml-1 text-xs text-muted">Their first job is getting seen.</span>
        </div>
      ) : null}
      {free.length ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 text-xs font-medium text-ink">Free by design:</span>
          <AppChips ids={free} apps={apps} />
          <span className="ml-1 text-xs text-muted">{free.length === 1 ? "Its funnel ends" : "Their funnels end"} at the download.</span>
        </div>
      ) : null}
    </div>
  );
}

export function FunnelCounts({ apps }: { apps: readonly GrowthApp[] }) {
  const rows = apps.filter((a) => a.funnel.some((s) => s.value != null));
  if (!rows.length) return <p className="text-sm text-muted">No app has funnel counts yet.</p>;
  const ids: string[] = [];
  for (const a of rows) for (const s of a.funnel) if (!ids.includes(stepKey(s.id))) ids.push(stepKey(s.id));
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-2xl text-left text-sm">
        <thead>
          <tr className="border-b border-hair text-xs text-faint">
            <th className="py-2 pr-3 font-medium">App</th>
            {ids.map((id) => <th key={id} className="py-2 pr-3 text-right font-medium">{stepName(id)}</th>)}
          </tr>
        </thead>
        <tbody>
          {rows.map((a) => (
            <tr key={a.productId} className="border-b border-hair-2 last:border-0">
              <td className="py-2.5 pr-3"><Link href={appHref(a.productId)} className="font-medium text-ink hover:underline">{a.name}</Link></td>
              {ids.map((id) => {
                const step = a.funnel.find((s) => stepKey(s.id) === id);
                return (
                  <td key={id} className="py-2.5 pr-3 text-right tabular-nums">
                    {!step || isDark(step) ? <DarkChip /> : step.status === "partial" && step.value === 0 ? <span className="text-2xs text-faint">none counted yet</span> : <>{step.status === "partial" ? <span className="mr-1 text-2xs text-seam">at least</span> : null}{count(step.value)}</>}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function StepByStep({ steps, entry, name = "app" }: { steps: readonly FunnelStep[]; entry: FunnelBoardEntry | null; name?: string }) {
  return (
    <div data-step-by-step>
      <FunnelFlow id={`flow-${name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}`} cols={appFlowColumns(steps, entry)} />
    </div>
  );
}

function Kicker({ children, tone = "text-muted" }: { children: ReactNode; tone?: string }) {
  return <div className={`text-xs font-bold uppercase tracking-wider ${tone}`}>{children}</div>;
}

function CompareBar({ label, rate, max, color, strong = false }: { label: string; rate: number | null | undefined; max: number; color: string; strong?: boolean }) {
  const width = rate != null && max > 0 ? Math.max(3, (rate / max) * 100) : 0;
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-baseline justify-between gap-3">
        <span className="text-xs text-muted tabular-nums">{label}</span>
        <span className={`text-xl font-semibold tracking-tight ${strong ? "text-crit" : "text-ink"}`}>{percent(rate)}</span>
      </div>
      <span className="block h-2 w-full rounded-pill bg-panel" aria-hidden>
        <span className="block h-2 rounded-pill" style={{ width: `${width}%`, background: color }} />
      </span>
    </div>
  );
}

export function BiggestDropCard({ entry, window }: { entry: FunnelBoardEntry; window: string }) {
  const leak = entry.biggestLeak;
  if (!leak) return null;
  const t = entry.transitions.find((x) => x.id === leak.transitionId);
  const before = leak.kind === "fell" ? t?.previousRate : t?.middle;
  return (
    <section className="flex flex-col gap-3 rounded-2xl border border-crit-line bg-crit-soft p-4" data-biggest-drop>
      <Kicker tone="text-crit">{leak.kind === "fell" ? "Biggest drop" : "Biggest leak"}</Kicker>
      <h3 className="text-lg font-semibold tracking-tight text-ink">{t ? leakTitle(t, leak.kind) : stepName(leak.transitionId)}</h3>
      {t ? (
        <div className="flex flex-col gap-2.5">
          <CompareBar label={leak.kind === "fell" ? "the 30 days before" : "your apps' middle"} rate={before} max={Math.max(before ?? 0, t.rate ?? 0)} color="var(--faint)" />
          <CompareBar
            label={`${window || "this window"}${t.nTo != null && t.nFrom != null ? ` · ${count(t.nTo)} of ${count(t.nFrom)}` : ""}`}
            rate={t.rate}
            max={Math.max(before ?? 0, t.rate ?? 0)}
            color="var(--crit-fg)"
            strong
          />
        </div>
      ) : null}
      <p className="text-sm leading-relaxed text-ink">{leak.sentence}</p>
      {worthProse(entry) ? <p className="text-sm font-medium text-ink">{worthProse(entry)}</p> : null}
    </section>
  );
}

export type Week = { end: string; value: number | null };

export function weekly(points: readonly SeriesPoint[] | undefined, end: string, weeks: number): Week[] {
  const endMs = Date.parse(`${end.slice(0, 10)}T00:00:00Z`);
  if (Number.isNaN(endMs)) return [];
  const out: Week[] = [];
  for (let w = weeks - 1; w >= 0; w--) {
    const last = endMs - w * 7 * 86_400_000;
    const first = last - 6 * 86_400_000;
    let sum = 0;
    let any = false;
    for (const p of points ?? []) {
      const at = Date.parse(`${p.date.slice(0, 10)}T00:00:00Z`);
      if (at >= first && at <= last && p.value != null) {
        sum += p.value;
        any = true;
      }
    }
    out.push({ end: new Date(last).toISOString().slice(0, 10), value: any ? sum : null });
  }
  return out;
}

function lastDated(points: readonly SeriesPoint[] | undefined): string {
  const dated = (points ?? []).filter((p) => p.value != null && p.date);
  return dated.length ? dated[dated.length - 1].date : "";
}

const VOLUME_WEEKS = 10;

export function volumeWeeks(app: GrowthApp): { views: Week[]; downloads: Week[] } | null {
  const end = [lastDated(app.series.impressions), lastDated(app.series.units)].filter(Boolean).sort()[0] ?? "";
  if (!end || !lastDated(app.series.impressions)) return null;
  const views = weekly(app.series.impressions, end, VOLUME_WEEKS);
  const downloads = weekly(app.series.units, end, VOLUME_WEEKS);
  const full = (rows: Week[]) => rows.filter((r) => r.value != null).length >= 4;
  return full(views) && full(downloads) ? { views, downloads } : null;
}

function WeekBars({ rows, color, label }: { rows: Week[]; color: string; label: string }) {
  const max = Math.max(...rows.map((r) => r.value ?? 0), 1);
  return (
    <div className="flex flex-col gap-1">
      <div className="text-xs text-muted">{label}</div>
      <div className="flex h-12 items-end gap-1.5 border-b border-hair-2" role="img" aria-label={`${label}: ${rows.map((r) => (r.value == null ? "no data" : count(r.value))).join(", ")}`}>
        {rows.map((r) => (
          <span key={r.end} className="flex h-full flex-1 items-end" title={`Week to ${shortDate(r.end)}: ${r.value == null ? "no data" : count(r.value)}`}>
            {r.value == null ? null : <span className="mx-auto w-3/5 rounded-t-sm" style={{ height: `${Math.max(4, (r.value / max) * 100)}%`, background: color }} />}
          </span>
        ))}
      </div>
    </div>
  );
}

export function VolumeCard({ app }: { app: GrowthApp }) {
  const weeks = volumeWeeks(app);
  if (!weeks) return null;
  const range = dateRange(weeks.views[0].end, weeks.views[weeks.views.length - 1].end);
  const first = weeks.views.find((r) => r.value != null);
  const last = [...weeks.views].reverse().find((r) => r.value != null);
  const firstDl = weeks.downloads.find((r) => r.value != null);
  const lastDl = [...weeks.downloads].reverse().find((r) => r.value != null);
  return (
    <section className="flex flex-col gap-3 rounded-2xl border border-hair bg-panel p-4" data-volume-card>
      <Kicker>Views and downloads, week by week</Kicker>
      <p className="text-sm text-ink">
        Store views went from <span className="font-semibold tabular-nums">{count(first?.value)}</span> to <span className="font-semibold tabular-nums">{count(last?.value)}</span> a week; new downloads from <span className="font-semibold tabular-nums">{count(firstDl?.value)}</span> to <span className="font-semibold tabular-nums">{count(lastDl?.value)}</span>.
      </p>
      <WeekBars rows={weeks.views} color="color-mix(in srgb, var(--viz-2) 40%, var(--panel))" label="Store views per week" />
      <WeekBars rows={weeks.downloads} color="var(--viz-2)" label="New downloads per week" />
      <div className="text-2xs text-faint">Weeks ending {range}</div>
    </section>
  );
}

export function AdsSalesCard({ app }: { app: GrowthApp }) {
  const cpi = app.kpis.ad_cpa_usd;
  const proceeds = app.kpis.proceeds_usd;
  const units = app.kpis.units;
  if (!cpi?.hasData || cpi.value == null || !proceeds?.hasData || proceeds.value == null || units?.value == null) return null;
  return (
    <section className="flex flex-col gap-3 rounded-2xl border border-hair bg-panel p-4" data-ads-sales-card>
      <Kicker>Ads next to sales</Kicker>
      <div className="grid grid-cols-2 gap-3">
        <div>
          <div className="text-2xl font-semibold tracking-tight text-ink tabular-nums">{formatKpi(cpi)}</div>
          <div className="text-xs text-muted">Cost per install</div>
          <div className="text-2xs text-faint tabular-nums">{formatKpi(app.kpis.ad_conversions)} ad installs, {formatKpi(app.kpis.ad_spend_usd)} · {kpiPeriod(cpi)}</div>
        </div>
        <div>
          <div className="text-2xl font-semibold tracking-tight text-ink tabular-nums">{formatKpi(proceeds)}</div>
          <div className="text-xs text-muted">Proceeds</div>
          <div className="text-2xs text-faint tabular-nums">from {formatKpi(units)} new downloads · {kpiPeriod(proceeds)}</div>
        </div>
      </div>
      <p className="text-xs text-muted">Whether people who came from ads buy as often as everyone else is not measured yet.</p>
      <Link href={adsHref({ product: app.productId, window: 30 })} className="text-sm font-medium text-work hover:underline">See this app&apos;s campaigns →</Link>
    </section>
  );
}

function sentence(text: string): string {
  const t = text.trim();
  return t && !/[.!?]$/.test(t) ? `${t}.` : t;
}

export function worthProse(entry: FunnelBoardEntry): string {
  const w = entry.worth;
  const basis = entry.biggestLeak?.kind === "fell" ? "at its own earlier rate" : "at your apps' middle";
  if (w?.usdMonth != null) return `Fixing it is worth about $${Math.round(w.usdMonth).toLocaleString("en-US")} a month, ${basis}.`;
  if (w?.downloadsMonth != null) return `Fixing it is worth about ${Math.round(w.downloadsMonth).toLocaleString("en-US")} more downloads a month, ${basis}.`;
  return "";
}

export function funnelAnswer(board: FunnelBoard, apps: readonly GrowthApp[]): string {
  const parts: string[] = [];
  const all = board.all;
  const window = board.windowStart && board.windowEnd ? `From ${shortDate(board.windowStart)} to ${shortDate(board.windowEnd)}, ` : "";
  const first = all?.transitions[0];
  if (all && first?.nFrom != null) {
    const of = all.appCount != null ? `one of your ${count(all.appCount)} apps` : "one of your apps";
    parts.push(`${window}${count(first.nFrom)} people ${stepKey(first.from) === "seen" ? `saw ${of} in the App Store` : `reached "${stepName(first.from).toLowerCase()}" in ${of}`}.`);
    const dl = all.transitions.find((t) => stepKey(t.to) === "download");
    const paid = all.transitions.find((t) => MONEY_STEPS.has(stepKey(t.to)));
    if (dl?.nTo != null && paid?.nTo != null) parts.push(`${count(dl.nTo)} downloaded and ${count(paid.nTo)} paid.`);
    else if (dl?.nTo != null) parts.push(`${count(dl.nTo)} downloaded.`);
  }
  const top = board.apps.find((a) => a.biggestLeak);
  if (top?.biggestLeak) {
    const name = apps.find((a) => a.productId === top.productId)?.name ?? top.name;
    parts.push(`The leak that costs the most is in ${name}. ${sentence(top.biggestLeak.sentence)}`.trim());
    const worth = worthProse(top);
    if (worth) parts.push(worth);
  } else if (board.apps.length) {
    parts.push("No app has a step clearly behind your apps' middle right now.");
  } else {
    parts.push("No app has enough visits to judge yet.");
  }
  return parts.join(" ");
}

export function appFunnelSubtitle(app: GrowthApp, board: FunnelBoard | null): string {
  const shared = funnelPeriods(app.funnel).shared || (board ? boardWindow(board) : "");
  return `${shared ? `${shared}, compared with the 30 days before. ` : ""}Each block is how many people got there; the share between blocks is how many moved on. Hover a share to compare it.`;
}

export function appFunnelState(app: GrowthApp, board: FunnelBoard | null): "full" | "counts" | "fallback" | "undated" {
  if (funnelPeriods(app.funnel).undated) return "undated";
  if (!board) return "fallback";
  return entryFor(board, app.productId, app.aliases) ? "full" : "counts";
}

export function AppFunnelNote({ app, board }: { app: GrowthApp; board: FunnelBoard }) {
  const ids = new Set([app.productId, ...app.aliases]);
  if (board.freeByDesign.some((id) => ids.has(id))) return <p className="text-sm text-muted">{app.name} is free by design, so its funnel ends at the download.</p>;
  if (board.tooFew.some((id) => ids.has(id))) return <p className="text-sm text-muted">Too few visits to judge the share between steps yet. The counts are below.</p>;
  return <p className="text-sm text-muted">The shares between steps are not on the board for {app.name} yet. The counts are below.</p>;
}
