import Link from "next/link";
import type { CSSProperties, ReactNode } from "react";

import { AppGlyph } from "@/components/growth/GrowthKit";
import {
  boardColumns,
  darkStepSource,
  entryFor,
  isDark,
  leakBasisWords,
  leakTitle,
  modelWords,
  percent,
  shortTransitionWords,
  stepKey,
  stepName,
  transitionWords,
  worthWords,
  type FunnelBoard,
  type FunnelBoardEntry,
  type FunnelTransition,
} from "@/lib/funnel";
import { dateRange, formatKpi, funnelPeriods, kpiPeriod, shortDate, type FunnelStep, type GrowthApp, type SeriesPoint } from "@/lib/growth";
import { adsHref, appHref } from "@/lib/links";

const MONEY_STEPS = new Set(["paid", "first_payment", "renewed", "trial"]);
const BLUE_MIX = [62, 54, 47, 41, 36, 32, 30];

function stepFill(id: string, index: number): string {
  if (MONEY_STEPS.has(stepKey(id))) return "color-mix(in srgb, var(--viz-1) 70%, var(--panel))";
  return `color-mix(in srgb, var(--viz-2) ${BLUE_MIX[Math.min(index, BLUE_MIX.length - 1)]}%, var(--panel))`;
}

function count(n: number | null | undefined): string {
  return n == null ? "—" : Math.round(n).toLocaleString("en-US");
}

function logShare(value: number, max: number): number {
  if (value <= 1 || max <= 1) return 0;
  return Math.log10(value) / Math.log10(max);
}

const TONE_TEXT: Record<string, string> = { good: "text-good", bad: "text-crit", neutral: "text-ink" };
const TONE_DOT: Record<string, string> = { good: "bg-good", bad: "bg-crit", neutral: "bg-faint" };
const TONE_CHIP: Record<string, string> = {
  good: "border-good-line bg-good-soft text-good",
  bad: "border-crit-line bg-crit-soft text-crit",
  neutral: "border-hair bg-soft text-ink",
};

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
  const max = Math.max(...steps.map((s) => s.value ?? 0), 1);
  const hasPageCaveat = all.transitions.some((t) => stepKey(t.from) === "page" && stepKey(t.to) === "download");
  const columns: CSSProperties = { gridTemplateColumns: `repeat(${steps.length}, minmax(0, 1fr))` };
  return (
    <div className="flex flex-col gap-3" data-portfolio-funnel>
      <ol className="flex flex-col gap-2 sm:hidden">
        {steps.map((step, i) => (
          <li key={step.id} className="flex flex-col gap-1">
            {step.into ? (
              <span className={`inline-flex self-start rounded-md border px-1.5 py-0.5 text-xs font-medium tabular-nums ${TONE_CHIP[step.into.tone]}`}>{transitionWords(step.into)}</span>
            ) : null}
            <div className="flex items-baseline justify-between gap-2">
              <span className="text-sm font-semibold text-ink">{step.name}</span>
              <span className="text-xs text-faint tabular-nums">{step.dark ? "not measured" : ""}</span>
            </div>
            {step.dark ? (
              <div className="rounded-md border border-dashed border-faint px-3 py-1.5 text-xs text-faint" data-dark-step>Nothing measures this step yet.</div>
            ) : (
              <div className="flex h-8 items-center rounded-md px-3 text-sm font-semibold text-ink tabular-nums" style={{ width: `${Math.max(22, logShare(step.value ?? 0, max) * 100)}%`, background: stepFill(step.id, i) }}>
                {count(step.value)}
              </div>
            )}
          </li>
        ))}
      </ol>
      <div className="hidden items-end gap-3 sm:grid" style={columns}>
        {steps.map((step, i) => {
          const height = step.dark ? 55 : Math.max(10, logShare(step.value ?? 0, max) * 100);
          return (
            <div key={step.id} className="flex min-w-0 flex-col justify-end gap-1">
              <div className="text-2xs leading-tight text-muted sm:text-xs">{step.name}</div>
              <div className={`text-md font-semibold tabular-nums sm:text-xl ${step.dark ? "text-faint" : "text-ink"}`}>{step.dark ? "—" : count(step.value)}</div>
              <div className="flex h-36 items-end">
                {step.dark ? (
                  <div className="w-full rounded-md border border-dashed border-faint" style={{ height: `${height}%` }} data-dark-step title="Nothing measures this step yet" />
                ) : (
                  <div className="w-full rounded-md" style={{ height: `${height}%`, background: stepFill(step.id, i) }} />
                )}
              </div>
            </div>
          );
        })}
      </div>
      <div className="hidden gap-3 sm:grid" style={columns}>
        {steps.map((step) => (
          <div key={step.id} className="min-w-0">
            {step.into ? (
              <span className={`inline-flex max-w-full rounded-md border px-1.5 py-0.5 text-2xs font-medium leading-tight tabular-nums sm:text-xs ${TONE_CHIP[step.into.tone]}`} title={transitionWords(step.into)}>
                {shortTransitionWords(step.into)}
              </span>
            ) : step.dark ? (
              <DarkChip />
            ) : null}
          </div>
        ))}
      </div>
      {hasPageCaveat ? (
        <p className="text-xs text-faint">
          Some people download straight from the search result without opening the page, so the share who downloaded after opening the page can look better than it is.
        </p>
      ) : null}
    </div>
  );
}

function trackMax(board: FunnelBoard, id: string): number {
  let max = board.middle[id] ?? 0;
  for (const entry of board.apps) {
    const t = entry.transitions.find((x) => x.id === id);
    if (t?.rate != null && t.judgeable) max = Math.max(max, t.rate);
    if (t?.middle != null) max = Math.max(max, t.middle);
  }
  return Math.min(1, Math.max(max * 1.12, 0.01));
}

function Track({ t, max }: { t: FunnelTransition; max: number }) {
  if (t.rate == null) return null;
  const middle = t.middle;
  const at = Math.min(100, (t.rate / max) * 100);
  return (
    <span className="relative mt-1 block h-1.5 w-full max-w-28 rounded-pill bg-soft-2" aria-hidden>
      {middle != null ? <span className="absolute -top-0.5 h-2.5 w-px bg-faint" style={{ left: `${Math.min(100, (middle / max) * 100)}%` }} /> : null}
      <span className={`absolute -top-0.5 h-2.5 w-2.5 -translate-x-1/2 rounded-full ring-2 ring-panel ${TONE_DOT[t.tone]}`} style={{ left: `${at}%` }} />
    </span>
  );
}

function RateCell({ t, max, freeByDesign, column }: { t: FunnelTransition | undefined; max: number; freeByDesign: boolean; column: { to: string } }) {
  if (!t) return freeByDesign || MONEY_STEPS.has(stepKey(column.to)) ? <DarkChip>no paid step</DarkChip> : <DarkChip />;
  if (!t.judgeable || t.rate == null) {
    return (
      <span className="flex flex-col">
        <span className="font-semibold tabular-nums text-faint">—</span>
        <span className="text-2xs text-faint tabular-nums">{count(t.nTo)} of {count(t.nFrom)} · too few to judge</span>
      </span>
    );
  }
  const was = t.tone === "bad" && t.previousRate != null ? ` · was ${percent(t.previousRate)}` : "";
  return (
    <span className="flex flex-col" title={`${transitionWords(t)}${t.middle != null ? `. Your apps' middle: ${percent(t.middle)}` : ""}`}>
      <span className={`font-semibold tabular-nums ${TONE_TEXT[t.tone]}`}>{percent(t.rate)}</span>
      <Track t={t} max={max} />
      <span className="mt-0.5 text-2xs text-faint tabular-nums">{count(t.nTo)} of {count(t.nFrom)}{was}</span>
    </span>
  );
}

function LeakWords({ entry }: { entry: FunnelBoardEntry }) {
  const leak = entry.biggestLeak;
  if (!leak) return <span className="text-sm text-faint">No step clearly behind</span>;
  const t = entry.transitions.find((x) => x.id === leak.transitionId);
  return (
    <span className="flex flex-col gap-0.5">
      <span className="font-semibold text-ink">{t ? leakTitle(t, leak.kind) : stepName(leak.transitionId)}</span>
      <span className="text-xs leading-snug text-muted">{leak.sentence}</span>
    </span>
  );
}

function Worth({ entry, inline = false }: { entry: FunnelBoardEntry; inline?: boolean }) {
  const w = worthWords(entry.worth);
  if (!w) return inline ? null : <span className="text-faint">—</span>;
  const extra = entry.worth?.usdMonth != null && entry.worth.downloadsMonth != null ? ` · +${Math.round(entry.worth.downloadsMonth).toLocaleString("en-US")} downloads` : "";
  const basis = leakBasisWords(entry.biggestLeak);
  if (inline) {
    return (
      <span className="text-sm text-muted">
        Worth fixing: <span className="font-semibold tabular-nums text-ink">{w.value}</span> {w.unit}{extra}{basis ? `, ${basis}` : ""}
      </span>
    );
  }
  return (
    <span className="flex flex-col">
      <span className="font-semibold tabular-nums text-ink">{w.value}</span>
      <span className="text-2xs text-faint">{w.unit}{extra}{basis ? `, ${basis}` : ""}</span>
    </span>
  );
}

function AppCell({ entry, app }: { entry: FunnelBoardEntry; app: GrowthApp | undefined }) {
  const name = app?.name ?? entry.name;
  return (
    <span className="flex items-center gap-2">
      <AppGlyph productId={entry.productId} name={name} size="sm" />
      <span className="flex min-w-0 flex-col">
        <Link href={appHref(entry.productId)} className="font-medium text-ink hover:underline">{name}</Link>
        {modelWords(entry.model) ? <span className="text-2xs text-faint">{modelWords(entry.model)}</span> : null}
      </span>
    </span>
  );
}

export function LeakBoard({ board, apps }: { board: FunnelBoard; apps: readonly GrowthApp[] }) {
  const byId = new Map(apps.map((a) => [a.productId, a]));
  const columns = boardColumns(board);
  const maxes = new Map(columns.map((c) => [c.id, trackMax(board, c.id)]));
  const free = new Set(board.freeByDesign);
  const firstFrom = columns[0]?.from ?? "";
  const seenOf = (entry: FunnelBoardEntry) => entry.transitions.find((t) => t.from === firstFrom)?.nFrom ?? null;
  if (!board.apps.length) return <p className="text-sm text-muted">No app has enough visits to judge yet.</p>;
  return (
    <div data-leak-board>
      <div className="hidden overflow-x-auto md:block">
        <table className="w-full min-w-3xl text-left text-sm">
          <thead>
            <tr className="border-b border-hair text-xs text-faint">
              <th className="py-2 pr-3 font-medium">#</th>
              <th className="py-2 pr-3 font-medium">App</th>
              {firstFrom ? <th className="py-2 pr-3 text-right font-medium">{stepName(firstFrom)}</th> : null}
              {columns.map((c) => (
                <th key={c.id} className="py-2 pr-3 font-medium" title={`Share of ${stepName(c.from).toLowerCase()} who ${stepName(c.to).toLowerCase()}`}>{stepName(c.to)}</th>
              ))}
              <th className="py-2 pr-3 font-medium">Biggest leak</th>
              <th className="py-2 font-medium">Worth fixing</th>
            </tr>
          </thead>
          <tbody>
            {board.apps.map((entry, i) => (
              <tr key={entry.productId} className="border-b border-hair-2 align-top last:border-0">
                <td className="py-3 pr-3 tabular-nums text-faint">{i + 1}</td>
                <td className="py-3 pr-3"><AppCell entry={entry} app={byId.get(entry.productId)} /></td>
                {firstFrom ? <td className="py-3 pr-3 text-right font-medium tabular-nums text-ink">{count(seenOf(entry))}</td> : null}
                {columns.map((c) => (
                  <td key={c.id} className="py-3 pr-3">
                    <RateCell t={entry.transitions.find((t) => t.id === c.id)} max={maxes.get(c.id) ?? 1} freeByDesign={free.has(entry.productId)} column={c} />
                  </td>
                ))}
                <td className="max-w-64 py-3 pr-3"><LeakWords entry={entry} /></td>
                <td className="py-3"><Worth entry={entry} /></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <ol className="flex flex-col gap-3 md:hidden">
        {board.apps.map((entry, i) => (
          <li key={entry.productId} className="flex flex-col gap-3 rounded-xl border border-hair bg-panel p-3">
            <span className="flex items-start gap-2">
              <span className="pt-1 text-xs tabular-nums text-faint">{i + 1}</span>
              <AppCell entry={entry} app={byId.get(entry.productId)} />
            </span>
            <LeakWords entry={entry} />
            <Worth entry={entry} inline />
            <div className="grid grid-cols-2 gap-3 border-t border-hair-2 pt-3 text-sm">
              {firstFrom ? (
                <span className="flex flex-col">
                  <span className="text-2xs text-faint">{stepName(firstFrom)}</span>
                  <span className="font-semibold tabular-nums text-ink">{count(seenOf(entry))}</span>
                </span>
              ) : null}
              {columns.map((c) => (
                <span key={c.id} className="flex flex-col gap-0.5">
                  <span className="text-2xs text-faint">{stepName(c.to)}</span>
                  <RateCell t={entry.transitions.find((t) => t.id === c.id)} max={maxes.get(c.id) ?? 1} freeByDesign={free.has(entry.productId)} column={c} />
                </span>
              ))}
            </div>
          </li>
        ))}
      </ol>
    </div>
  );
}

export function FunnelLegend() {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted" data-funnel-legend>
      <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-full bg-good" aria-hidden />above your apps&apos; middle</span>
      <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-full bg-faint" aria-hidden />near the middle</span>
      <span className="inline-flex items-center gap-1.5"><span className="h-2 w-2 rounded-full bg-crit" aria-hidden />the leak: below the middle, or fell</span>
      <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-4 rounded-sm border border-dashed border-faint" aria-hidden />not measured yet</span>
      <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-px bg-faint" aria-hidden />the tick marks your apps&apos; middle</span>
    </div>
  );
}

function names(ids: readonly string[], apps: readonly GrowthApp[]): string[] {
  const byId = new Map(apps.map((a) => [a.productId, a.name]));
  return ids.map((id) => byId.get(id) ?? id.replace(/^product:/, ""));
}

function joinNames(words: string[]): string {
  if (words.length <= 1) return words[0] ?? "";
  return `${words.slice(0, -1).join(", ")} and ${words[words.length - 1]}`;
}

export function FoldedApps({ board, apps }: { board: FunnelBoard; apps: readonly GrowthApp[] }) {
  const few = names(board.tooFew, apps);
  const free = names(board.freeByDesign.filter((id) => !board.apps.some((a) => a.productId === id)), apps);
  if (!few.length && !free.length) return null;
  return (
    <p className="text-xs leading-relaxed text-muted" data-funnel-folded>
      {few.length ? (
        <>
          <span className="font-medium text-ink">Too few visits to judge yet:</span> {joinNames(few)}. Their first job is getting seen.{" "}
        </>
      ) : null}
      {free.length ? (
        <>
          <span className="font-medium text-ink">Free by design:</span> {joinNames(free)}, so {free.length === 1 ? "its funnel ends" : "their funnels end"} at the download.
        </>
      ) : null}
    </p>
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

function StepRow({ step, index, max }: { step: FunnelStep; index: number; max: number }) {
  const dark = isDark(step);
  const width = dark ? 100 : Math.max(16, logShare(step.value ?? 0, max) * 100);
  return (
    <li className="grid grid-cols-1 gap-1 sm:grid-cols-4 sm:items-center sm:gap-3">
      <div className="flex items-baseline justify-between gap-2 sm:flex-col sm:items-start sm:gap-0">
        <span className="text-sm font-semibold text-ink">{stepName(step.id, step.label)}</span>
        {dark ? <span className="text-xs text-faint">not measured</span> : step.status === "partial" ? <span className="text-xs text-seam">at least this many</span> : null}
      </div>
      <div className="sm:col-span-3">
        {dark ? (
          <div className="rounded-md border border-dashed border-faint px-3 py-1.5 text-xs text-faint" data-dark-step>{darkStepSource(step)}</div>
        ) : (
          <div className="flex h-8 items-center rounded-md px-3 text-sm font-semibold text-ink tabular-nums" style={{ width: `${width}%`, background: stepFill(step.id, index) }}>
            {count(step.value)}
          </div>
        )}
      </div>
    </li>
  );
}

function MoveChip({ t }: { t: FunnelTransition }) {
  const bits: string[] = [];
  if (t.previousRate != null) bits.push(`was ${percent(t.previousRate)}`);
  if (t.middle != null) bits.push(`your apps' middle ${percent(t.middle)}`);
  if (!t.judgeable) bits.push("too few to judge");
  return (
    <li className="grid grid-cols-1 sm:grid-cols-4 sm:gap-3" data-funnel-move>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 sm:col-span-3 sm:col-start-2">
        <span className={`inline-flex rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums ${t.judgeable ? TONE_CHIP[t.tone] : TONE_CHIP.neutral}`}>
          {t.tone === "bad" ? "↓ " : ""}{transitionWords(t)}
        </span>
        {bits.length ? <span className="text-xs text-muted tabular-nums">{bits.join(" · ")}</span> : null}
      </div>
    </li>
  );
}

export function StepByStep({ steps, entry }: { steps: readonly FunnelStep[]; entry: FunnelBoardEntry | null }) {
  const max = Math.max(...steps.map((s) => s.value ?? 0), 1);
  const into = new Map<string, FunnelTransition>();
  for (const t of entry?.transitions ?? []) into.set(stepKey(t.to), t);
  return (
    <ol className="flex flex-col gap-2" data-step-by-step>
      {steps.map((step, i) => {
        const t = into.get(stepKey(step.id));
        return [
          t && !isDark(step) ? <MoveChip key={`${step.id}-move`} t={t} /> : null,
          <StepRow key={step.id} step={step} index={i} max={max} />,
        ];
      })}
    </ol>
  );
}

function Kicker({ children, tone = "text-muted" }: { children: ReactNode; tone?: string }) {
  return <div className={`text-xs font-bold uppercase tracking-wider ${tone}`}>{children}</div>;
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
        <div className="grid grid-cols-2 gap-3">
          <div>
            <div className="text-2xl font-semibold tracking-tight text-ink tabular-nums">{percent(before)}</div>
            <div className="text-xs text-muted">{leak.kind === "fell" ? "the 30 days before" : "your apps' middle"}</div>
          </div>
          <div>
            <div className="text-2xl font-semibold tracking-tight text-crit tabular-nums">{percent(t.rate)}</div>
            <div className="text-xs text-muted tabular-nums">{window || "this window"}{t.nTo != null && t.nFrom != null ? ` · ${count(t.nTo)} of ${count(t.nFrom)}` : ""}</div>
          </div>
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
      <div className="flex h-14 items-end gap-1" role="img" aria-label={`${label}: ${rows.map((r) => (r.value == null ? "no data" : count(r.value))).join(", ")}`}>
        {rows.map((r) => (
          <span key={r.end} className="flex h-full flex-1 items-end" title={`Week to ${shortDate(r.end)}: ${r.value == null ? "no data" : count(r.value)}`}>
            {r.value == null ? null : <span className="w-full rounded-sm" style={{ height: `${Math.max(4, (r.value / max) * 100)}%`, background: color }} />}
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
      <WeekBars rows={weeks.views} color="var(--viz-2)" label="Store views per week" />
      <WeekBars rows={weeks.downloads} color="var(--viz-1)" label="New downloads per week" />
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
  return `${shared ? `${shared}, compared with the 30 days before. ` : ""}Each step shows how many people got there and the share who moved on. Bar length uses a log scale. A dashed step is not measured yet and says what would measure it.`;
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
