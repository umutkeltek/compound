import type { CSSProperties, ReactNode } from "react";

import { ArrowDownIcon, ArrowUpIcon, LockIcon } from "@/components/kit/icons";
import { TooltipCard } from "@/components/kit/TooltipCard";
import { darkStepSource, isDark, moveWords, percent, stepKey, stepName, transitionWords, type FunnelBoardEntry, type FunnelTransition } from "@/lib/funnel";
import type { FunnelStep } from "@/lib/growth";


const MONEY = new Set(["paid", "first_payment", "renewed", "trial"]);
const PROMISE = /promises no tracking/i;

export type FlowColumn = {
  key: string;
  name: string;
  value: number | null;
  kind: "measured" | "marker" | "dark";
  atLeast: boolean;
  notes: string[];
  darkLabel: string;
  darkSub: string;
  money: boolean;
  into: FunnelTransition | null;
  sides: { key: string; value: number }[];
};

const SIDES: Record<string, { name: string; short: (n: number) => string; note: string }> = {
  trial: { name: "Free trials started", short: (n) => `${count(n)} free ${n === 1 ? "trial" : "trials"}`, note: "Started the plan with a free trial, before any payment" },
  renewed: { name: "Renewed", short: (n) => `${count(n)} ${n === 1 ? "renewal" : "renewals"}`, note: "Paid again for another period" },
  refunded: { name: "Refunded", short: (n) => `${count(n)} refunded`, note: "Asked Apple for their money back" },
};
const SIDE_ANCHORS = new Set(["paid", "first_payment"]);

function count(n: number | null | undefined): string {
  return n == null ? "—" : Math.round(n).toLocaleString("en-US");
}

function darkColumn(key: string, name: string, notes: string[], promise: boolean): FlowColumn {
  return {
    key,
    name,
    value: null,
    kind: "dark",
    atLeast: false,
    notes,
    darkLabel: promise ? "Kept private" : "Not counted",
    darkSub: promise ? "This app promises to collect nothing" : "",
    money: MONEY.has(key),
    into: null,
    sides: [],
  };
}
export function appFlowColumns(steps: readonly FunnelStep[], entry: FunnelBoardEntry | null): FlowColumn[] {
  const into = new Map<string, FunnelTransition>();
  for (const t of entry?.transitions ?? []) into.set(stepKey(t.to), t);
  const out: FlowColumn[] = [];
  const anchored = steps.some((s) => SIDE_ANCHORS.has(stepKey(s.id)) && !isDark(s));
  const sides: { key: string; value: number }[] = [];
  for (const s of steps) {
    const key = stepKey(s.id);
    const dark = isDark(s);
    if (SIDES[key] && !dark && anchored && s.value != null) {
      if (s.value > 0) sides.push({ key, value: s.value });
      continue;
    }
    if (dark) {
      const note = darkStepSource(s);
      const prev = out[out.length - 1];
      if (prev?.kind === "dark") {
        prev.name = `${prev.name} · ${stepName(s.id, s.label)}`;
        prev.key = `${prev.key}+${key}`;
        if (!prev.notes.includes(note)) prev.notes.push(note);
        if (PROMISE.test(note)) Object.assign(prev, darkColumn(prev.key, prev.name, prev.notes, true));
        continue;
      }
      out.push(darkColumn(key, stepName(s.id, s.label), [note], PROMISE.test(note)));
      continue;
    }
    const t = into.get(key) ?? null;
    const marker = key === "opened" && !t && out.length > 0;
    out.push({
      key,
      name: stepName(s.id, s.label),
      value: s.value,
      kind: marker ? "marker" : "measured",
      atLeast: s.status === "partial",
      notes: s.status === "partial" && s.note ? [s.note] : [],
      darkLabel: "",
      darkSub: "",
      money: MONEY.has(key),
      into: t,
      sides: [],
    });
  }
  const anchor = out.find((c) => SIDE_ANCHORS.has(c.key) && c.kind === "measured");
  if (anchor) anchor.sides = Object.keys(SIDES).flatMap((k) => sides.filter((x) => x.key === k));
  return out;
}

export type PortfolioStep = { id: string; name: string; value: number | null; dark: boolean; into: FunnelTransition | null };
export function portfolioFlowColumns(steps: readonly PortfolioStep[], privateApps: number): FlowColumn[] {
  return steps.map((s) => {
    if (s.dark) {
      const one = privateApps === 1;
      const notes = ["Only a count inside an app lights these steps."];
      if (privateApps) notes.push(`${privateApps} of your apps ${one ? "promises" : "promise"} to collect nothing, so ${one ? "its steps stay" : "their steps stay"} dark on purpose.`);
      return { ...darkColumn(s.id, s.name, notes, false), darkLabel: "Not counted", darkSub: privateApps ? `${privateApps} ${one ? "app keeps" : "apps keep"} this private` : "" };
    }
    const key = stepKey(s.id);
    return { key, name: s.name, value: s.value, kind: "measured", atLeast: false, notes: [], darkLabel: "", darkSub: "", money: MONEY.has(key), into: s.into, sides: [] };
  });
}
export function privateAppCount(apps: readonly { funnel: readonly FunnelStep[] }[]): number {
  return apps.filter((a) => a.funnel.some((s) => isDark(s) && PROMISE.test(s.note ?? ""))).length;
}

const COL = 200;
const H = 172;
const MID = H / 2;
const HMAX = 164;
const GATE = 14;

function heightOf(v: number | null, max: number): number {
  if (v == null) return 0;
  if (v <= 0) return 1.5;
  return Math.max(5, HMAX * Math.pow(v / Math.max(max, 1), 0.4));
}

const fillOf = (money: boolean) => (money ? "var(--viz-1)" : "var(--viz-2)");
const mix = (color: string, pct: number) => `color-mix(in srgb, ${color} ${pct}%, transparent)`;

type Segment = {
  a: number;
  b: number;
  xa: number;
  xb: number;
  ha: number;
  hb: number;
  lost: number | null;
  adjacent: boolean;
  t: FunnelTransition | null;
  from: string;
  to: string;
};

function segments(cols: readonly FlowColumn[], max: number): Segment[] {
  const anchors = cols.map((c, i) => (c.kind === "measured" && c.value != null ? i : -1)).filter((i) => i >= 0);
  const out: Segment[] = [];
  for (let k = 1; k < anchors.length; k++) {
    const a = anchors[k - 1];
    const b = anchors[k];
    const ca = cols[a];
    const cb = cols[b];
    out.push({
      a,
      b,
      xa: a * COL + GATE,
      xb: b * COL,
      ha: heightOf(ca.value, max),
      hb: heightOf(cb.value, max),
      lost: ca.value != null && cb.value != null && ca.value > cb.value ? ca.value - cb.value : null,
      adjacent: b === a + 1,
      t: cb.into,
      from: fillOf(ca.money),
      to: fillOf(cb.money),
    });
  }
  return out;
}
function bandPath(s: Segment): string {
  const xm = (s.xa + s.xb) / 2;
  const ta = MID - s.ha / 2;
  const tb = MID - s.hb / 2;
  const ba = MID + s.ha / 2;
  const bb = MID + s.hb / 2;
  return `M ${s.xa} ${ta} C ${xm} ${ta} ${xm} ${tb} ${s.xb} ${tb} L ${s.xb} ${bb} C ${xm} ${bb} ${xm} ${ba} ${s.xa} ${ba} Z`;
}

const pct = (x: number, total: number) => `${((x / total) * 100).toFixed(3)}%`;

const PILL_TONE: Record<string, string> = {
  good: "border-good-line bg-good-soft text-good",
  bad: "border-crit-line bg-crit-soft text-crit",
  neutral: "border-hair bg-panel text-ink",
};

export function ToneGlyph({ tone }: { tone: string }) {
  if (tone === "good") return <ArrowUpIcon size={12} className="text-good" />;
  if (tone === "bad") return <ArrowDownIcon size={12} className="text-crit" />;
  return null;
}

function RatePill({ t }: { t: FunnelTransition }) {
  const judged = t.judgeable && t.rate != null;
  const tone = judged ? t.tone : "neutral";
  const rows = [
    { label: "People", value: `${count(t.nTo)} of ${count(t.nFrom)}` },
    ...(t.previousRate != null ? [{ label: "The 30 days before", value: percent(t.previousRate) }] : []),
    ...(t.middle != null ? [{ label: "Your apps' middle", value: percent(t.middle) }] : []),
  ];
  return (
    <TooltipCard
      title={judged ? transitionWords(t) : "Too few people to judge this step yet"}
      rows={rows}
      trigger={
        <span
          tabIndex={0}
          className={`inline-flex cursor-default items-center gap-1 whitespace-nowrap rounded-pill border px-2 py-0.5 text-xs font-semibold tabular-nums shadow-sm outline-none focus-visible:ring-2 focus-visible:ring-work ${PILL_TONE[tone]}`}
        >
          <ToneGlyph tone={tone} />
          {judged ? percent(t.rate) : `${count(t.nTo)} of ${count(t.nFrom)}`}
        </span>
      }
    />
  );
}

function ColumnHead({ col }: { col: FlowColumn }) {
  let value: ReactNode;
  if (col.kind === "dark") {
    value = (
      <span className="inline-flex items-center gap-1.5 text-sm font-medium text-faint" data-dark-step>
        <LockIcon size={13} />
        {col.darkLabel}
      </span>
    );
  } else if (col.kind === "marker") {
    value = (
      <span className="flex items-baseline gap-1 text-muted">
        <span className="text-xs">at least</span>
        <span className="text-xl font-semibold tracking-tight">{count(col.value)}</span>
      </span>
    );
  } else {
    value = (
      <span className="flex items-baseline gap-1">
        {col.atLeast ? <span className="text-xs text-muted">at least</span> : null}
        <span className="text-2xl font-semibold tracking-tight text-ink">{count(col.value)}</span>
      </span>
    );
  }
  const sub = col.kind === "dark" ? col.darkSub : col.kind === "marker" ? "a sample from Apple" : col.sides.map((x) => SIDES[x.key].short(x.value)).join(" · ");
  return (
    <div className="flex min-w-0 flex-col gap-0.5 pr-3">
      <span className="flex items-center gap-1.5 text-xs font-medium leading-tight text-muted">
        <span className="h-2 w-2 shrink-0 rounded-sm" style={{ background: col.kind === "dark" ? "transparent" : fillOf(col.money), border: col.kind === "dark" ? "1px dashed var(--faint)" : undefined }} aria-hidden />
        <span className="line-clamp-2" title={col.name}>{col.name}</span>
      </span>
      {value}
      <span className="min-h-4 text-2xs leading-tight text-faint">{sub}</span>
    </div>
  );
}

function FlowDrawing({ id, cols }: { id: string; cols: readonly FlowColumn[] }) {
  const max = Math.max(1, ...cols.map((c) => (c.kind === "measured" ? c.value ?? 0 : 0)));
  const W = cols.length * COL;
  const segs = segments(cols, max);
  const box: CSSProperties = { aspectRatio: `${W} / ${H}` };
  const hatch = `${id}-hatch`;
  const lastGate = Math.max(0, ...cols.map((c, i) => (c.kind === "measured" && c.value != null ? i * COL : 0)));
  const pillX = (s: Segment) => (s.adjacent ? (s.xa + s.xb) / 2 : ((s.b - 1) * COL + GATE + 6 + s.xb) / 2);
  return (
    <div className="flex flex-col">
      <div className="grid" style={{ gridTemplateColumns: `repeat(${cols.length}, minmax(0, 1fr))` }}>
        {cols.map((c) => (
          <ColumnHead key={c.key} col={c} />
        ))}
      </div>
      <div className="relative mt-3" style={box}>
        <svg viewBox={`0 0 ${W} ${H}`} className="absolute inset-0 h-full w-full overflow-visible" role="presentation" aria-hidden>
          <defs>
            <pattern id={hatch} width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <rect width="1.6" height="6" style={{ fill: "var(--panel)", opacity: 0.9 }} />
            </pattern>
            {segs.map((s) => (
              <linearGradient key={`g-${s.a}-${s.b}`} id={`${id}-g-${s.a}-${s.b}`} gradientUnits="userSpaceOnUse" x1={s.xa} y1="0" x2={s.xb} y2="0">
                <stop offset="0" style={{ stopColor: s.from, stopOpacity: s.adjacent ? 0.34 : 0.2 }} />
                <stop offset="1" style={{ stopColor: s.to, stopOpacity: s.adjacent ? 0.26 : 0.2 }} />
              </linearGradient>
            ))}
          </defs>

          <line x1="0" x2={lastGate + GATE} y1={MID} y2={MID} style={{ stroke: "var(--hair-2)" }} vectorEffect="non-scaling-stroke" />

          {cols.map((c, i) =>
            c.kind === "dark" ? (
              <rect key={`curtain-${c.key}`} x={i * COL - 6} y={MID - HMAX / 2} width={GATE + 12} height={HMAX} rx={6} style={{ fill: "var(--soft-2)", stroke: "var(--faint)", strokeOpacity: 0.7 }} strokeDasharray="3 3" vectorEffect="non-scaling-stroke" />
            ) : null,
          )}

          {segs.map((s) => (
            <g key={`seg-${s.a}-${s.b}`}>
              <path d={bandPath(s)} style={{ fill: `url(#${id}-g-${s.a}-${s.b})` }} />
              {s.adjacent ? null : <path d={bandPath(s)} style={{ fill: `url(#${hatch})` }} />}
            </g>
          ))}

          {cols.map((c, i) => {
            if (c.kind === "dark") return null;
            if (c.value == null) return null;
            const h = heightOf(c.value, max);
            if (c.kind === "marker") {
              return (
                <rect key={`gate-${c.key}`} x={i * COL} y={MID - h / 2} width={GATE} height={h} rx={3} style={{ fill: mix(fillOf(false), 30), stroke: fillOf(false) }} strokeDasharray="3 2" vectorEffect="non-scaling-stroke" />
              );
            }
            return <rect key={`gate-${c.key}`} x={i * COL} y={MID - h / 2} width={GATE} height={h} rx={3} style={{ fill: fillOf(c.money) }} />;
          })}
        </svg>

        {segs.map((s) =>
          s.t ? (
            <span key={`pill-${s.a}-${s.b}`} className="absolute -translate-x-1/2 -translate-y-1/2" style={{ left: pct(pillX(s), W), top: "50%" }}>
              <RatePill t={s.t} />
            </span>
          ) : null,
        )}
      </div>
      <div className="relative h-12">
        {segs.map((s) => {
          if (s.lost == null) return null;
          const bad = s.t?.tone === "bad" && s.t.judgeable;
          return (
            <span key={`lost-${s.a}-${s.b}`} className="absolute top-2 flex -translate-x-1/2 flex-col items-center whitespace-nowrap leading-tight" style={{ left: pct((s.xa + s.xb) / 2, W) }}>
              <span className={`text-sm font-semibold tabular-nums ${bad ? "text-crit" : "text-muted"}`}>−{count(s.lost)}</span>
              <span className="text-2xs text-faint">{s.adjacent ? "left here" : "left somewhere in here"}</span>
            </span>
          );
        })}
      </div>
    </div>
  );
}

function FlowList({ cols }: { cols: readonly FlowColumn[] }) {
  const max = Math.max(1, ...cols.map((c) => (c.kind === "measured" ? c.value ?? 0 : 0)));
  return (
    <ol className="flex flex-col gap-2">
      {cols.map((c) => (
        <li key={c.key} className="flex flex-col gap-1">
          {c.into ? (
            <span className="flex items-center gap-2 pl-1">
              <RatePill t={c.into} />
              <span className="text-xs text-muted">{c.into.judgeable && c.into.rate != null ? moveWords(c.into) : "too few to judge"}</span>
            </span>
          ) : null}
          <div className="flex items-baseline justify-between gap-2">
            <span className="text-sm font-medium text-ink">{c.name}</span>
            {c.kind === "dark" ? (
              <span className="inline-flex items-center gap-1 text-xs text-faint" data-dark-step>
                <LockIcon size={12} />
                {c.darkLabel}
              </span>
            ) : (
              <span className="text-md font-semibold tabular-nums text-ink">
                {c.atLeast || c.kind === "marker" ? <span className="mr-1 text-2xs font-normal text-muted">at least</span> : null}
                {count(c.value)}
              </span>
            )}
          </div>
          {c.kind === "dark" ? (
            <div className="hatch h-2 rounded-pill border border-dashed border-faint text-faint" />
          ) : (
            <div className="h-2 rounded-pill bg-soft-2">
              <div className="h-2 rounded-pill" style={{ width: `${Math.max(3, (heightOf(c.value, max) / HMAX) * 100)}%`, background: fillOf(c.money), opacity: c.kind === "marker" ? 0.45 : 1 }} />
            </div>
          )}
        </li>
      ))}
    </ol>
  );
}

function NumbersTable({ cols }: { cols: readonly FlowColumn[] }) {
  return (
    <details className="group text-sm" data-flow-table>
      <summary className="cursor-pointer select-none text-xs font-medium text-muted hover:text-ink">See the numbers</summary>
      <div className="mt-2 overflow-x-auto">
        <table className="w-full min-w-xl text-left text-sm">
          <thead>
            <tr className="border-b border-hair text-xs text-faint">
              <th className="py-1.5 pr-3 font-medium">Step</th>
              <th className="py-1.5 pr-3 text-right font-medium">People</th>
              <th className="py-1.5 pr-3 font-medium">Moved on</th>
              <th className="py-1.5 pr-3 text-right font-medium">The 30 days before</th>
              <th className="py-1.5 text-right font-medium">Your apps&apos; middle</th>
            </tr>
          </thead>
          <tbody>
            {cols.flatMap((c) => {
              const t = c.into;
              const row = (
                <tr key={c.key} className="border-b border-hair-2 align-top last:border-0">
                  <td className="py-1.5 pr-3 font-medium text-ink">{c.name}</td>
                  <td className="py-1.5 pr-3 text-right tabular-nums text-ink">{c.kind === "dark" ? "—" : `${c.atLeast || c.kind === "marker" ? "at least " : ""}${count(c.value)}`}</td>
                  <td className="py-1.5 pr-3 text-muted">
                    {c.kind === "dark" ? c.notes.join(" ") : t ? (t.judgeable && t.rate != null ? `${t.tone === "bad" ? "↓ " : ""}${transitionWords(t)}` : `${count(t.nTo)} of ${count(t.nFrom)} · too few to judge`) : c.kind === "marker" ? c.notes.join(" ") : ""}
                  </td>
                  <td className="py-1.5 pr-3 text-right tabular-nums text-muted">{t?.previousRate != null ? percent(t.previousRate) : ""}</td>
                  <td className="py-1.5 text-right tabular-nums text-muted">{t?.middle != null ? percent(t.middle) : ""}</td>
                </tr>
              );
              return [
                row,
                ...c.sides.map((x) => (
                  <tr key={`${c.key}-${x.key}`} className="border-b border-hair-2 last:border-0">
                    <td className="py-1.5 pr-3 font-medium text-ink">{SIDES[x.key].name}</td>
                    <td className="py-1.5 pr-3 text-right tabular-nums text-ink">{count(x.value)}</td>
                    <td className="py-1.5 pr-3 text-muted" colSpan={3}>{SIDES[x.key].note}</td>
                  </tr>
                )),
              ];
            })}
          </tbody>
        </table>
      </div>
    </details>
  );
}

export function FunnelFlow({ id, cols, caption }: { id: string; cols: readonly FlowColumn[]; caption?: ReactNode }) {
  return (
    <div className="flex flex-col gap-3" data-funnel-flow>
      <div className="hidden sm:block">
        <FlowDrawing id={id} cols={cols} />
      </div>
      <div className="sm:hidden">
        <FlowList cols={cols} />
      </div>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <FlowLegend dark={cols.some((c) => c.kind === "dark")} money={cols.some((c) => c.money && c.kind === "measured")} />
        {caption}
      </div>
      <NumbersTable cols={cols} />
    </div>
  );
}

function FlowLegend({ dark, money }: { dark: boolean; money: boolean }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted" data-flow-legend>
      <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm" style={{ background: "var(--viz-2)" }} aria-hidden />people</span>
      {money ? <span className="inline-flex items-center gap-1.5"><span className="h-2.5 w-2.5 rounded-sm" style={{ background: "var(--viz-1)" }} aria-hidden />paid</span> : null}
      {dark ? <span className="inline-flex items-center gap-1.5"><span className="hatch h-2.5 w-4 rounded-sm border border-dashed border-faint text-faint" aria-hidden />not counted: where people left is unknown</span> : null}
      <span className="text-faint">Small steps are drawn taller than true scale so they stay visible.</span>
    </div>
  );
}
