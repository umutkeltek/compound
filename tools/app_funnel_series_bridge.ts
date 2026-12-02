#!/usr/bin/env bun
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";

export type Runner = (method: string, path: string, body?: unknown) => unknown;

export type FunnelApp = {
  app_id: string;
  name: string;
  asc_app_id: string | null;
  model: string;
  events_enabled: boolean;
};

export type StepRow = { date: string; app_id: string; asc_app_id: string | null; step: string; installs: number; events: number };

export type CohortRow = {
  cohort_week: string;
  app_id: string;
  asc_app_id: string | null;
  installs: number;
  activated_7d: number;
  paywall_7d: number;
  purchased_30d: number;
  retained_d1: number;
  retained_d7: number;
  retained_d30: number;
  complete: boolean;
};

export type CaptureState = "ok" | "database_missing" | "no_rows" | "error";

export type Capture = {
  schema_version: "compound.app_funnel_capture.v1";
  state: CaptureState;
  checked_at: string;
  last_success_at: string | null;
  database: string;
  rows: { apps: number; daily_app_steps: number; cohorts: number };
  errors: string[];
  apps: FunnelApp[];
};

export type ReadResult = { capture: Capture; steps: StepRow[]; cohorts: CohortRow[] };

export const DATABASE = "app-funnel";

export const STEPS_SQL =
  "SELECT s.day AS date, s.app_id AS app_id, a.asc_app_id AS asc_app_id, s.step AS step, s.installs AS installs, s.events AS events " +
  "FROM daily_app_steps s LEFT JOIN apps a ON a.app_id = s.app_id ORDER BY s.day, s.app_id, s.step";

export const APPS_SQL = "SELECT app_id, name, asc_app_id, model, events_enabled FROM apps ORDER BY app_id";

const within = (column: string, days: number) =>
  `SUM(CASE WHEN i.${column} IS NOT NULL AND julianday(substr(i.${column}, 1, 10)) - julianday(i.install_day) <= ${days} THEN 1 ELSE 0 END)`;
const back = (days: number) =>
  `SUM(CASE WHEN EXISTS (SELECT 1 FROM install_days d WHERE d.app_id = i.app_id AND d.install_id = i.install_id AND d.day = date(i.install_day, '+${days} day')) THEN 1 ELSE 0 END)`;

export const COHORTS_SQL =
  "SELECT i.app_id AS app_id, a.asc_app_id AS asc_app_id, date(i.install_day, 'weekday 0', '-6 days') AS cohort_week, COUNT(*) AS installs, " +
  `${within("activated_at", 7)} AS activated_7d, ${within("first_paywall_at", 7)} AS paywall_7d, ${within("first_purchase_at", 30)} AS purchased_30d, ` +
  `${back(1)} AS retained_d1, ${back(7)} AS retained_d7, ${back(30)} AS retained_d30 ` +
  "FROM installs i LEFT JOIN apps a ON a.app_id = i.app_id " +
  // Installs made by test runs (the collector's test_installs table, copied from its test-installs.json) are not people.
  "WHERE NOT EXISTS (SELECT 1 FROM test_installs t WHERE t.app_id = i.app_id AND t.install_id = i.install_id) " +
  "GROUP BY i.app_id, cohort_week ORDER BY cohort_week, i.app_id";

function apiResult(response: unknown, what: string): unknown {
  const r = response as { success?: boolean; errors?: { message?: string }[]; result?: unknown };
  if (!r || r.success !== true) {
    const why = (r?.errors ?? []).map((e) => e.message ?? "").filter(Boolean).join("; ");
    throw new Error(`${what} failed${why ? `: ${why}` : ""}`);
  }
  return r.result;
}

function queryRows(run: Runner, accountId: string, databaseId: string, sql: string): Record<string, unknown>[] {
  const result = apiResult(run("POST", `/accounts/${accountId}/d1/database/${databaseId}/query`, { sql }), "D1 query") as { results?: Record<string, unknown>[] }[];
  return Array.isArray(result) && result[0]?.results ? result[0].results : [];
}

const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : Number(v ?? 0) || 0);
const str = (v: unknown) => (v === null || v === undefined || String(v).trim() === "" ? null : String(v).trim());

export function cohortComplete(cohortWeek: string, today: string): boolean {
  const end = new Date(`${cohortWeek}T00:00:00Z`);
  end.setUTCDate(end.getUTCDate() + 6 + 30);
  return end.toISOString().slice(0, 10) < today;
}

export function readAppFunnel(run: Runner, now: Date, zone: string, previousSuccess: string | null = null): ReadResult {
  const checked = now.toISOString();
  const today = checked.slice(0, 10);
  const capture: Capture = {
    schema_version: "compound.app_funnel_capture.v1",
    state: "error",
    checked_at: checked,
    last_success_at: previousSuccess,
    database: DATABASE,
    rows: { apps: 0, daily_app_steps: 0, cohorts: 0 },
    errors: [],
    apps: [],
  };
  try {
    if (!zone.trim()) throw new Error("no zone configured: pass --zone or set APP_FUNNEL_ZONE");
    const zones = apiResult(run("GET", `/zones?name=${encodeURIComponent(zone.trim())}`), "zone lookup") as { account?: { id?: string } }[];
    const accountId = zones?.[0]?.account?.id;
    if (!accountId) throw new Error("no Cloudflare account owns the configured zone");
    const dbs = apiResult(run("GET", `/accounts/${accountId}/d1/database?name=${DATABASE}`), "D1 database lookup") as { name?: string; uuid?: string }[];
    const db = (dbs ?? []).find((d) => d.name === DATABASE);
    if (!db?.uuid) {
      capture.state = "database_missing";
      return { capture, steps: [], cohorts: [] };
    }
    const apps = queryRows(run, accountId, db.uuid, APPS_SQL).map((r) => ({
      app_id: String(r.app_id),
      name: String(r.name ?? ""),
      asc_app_id: str(r.asc_app_id),
      model: String(r.model ?? ""),
      events_enabled: num(r.events_enabled) !== 0,
    }));
    const steps = queryRows(run, accountId, db.uuid, STEPS_SQL).map((r) => ({
      date: String(r.date),
      app_id: String(r.app_id),
      asc_app_id: str(r.asc_app_id),
      step: String(r.step),
      installs: num(r.installs),
      events: num(r.events),
    }));
    const cohorts = queryRows(run, accountId, db.uuid, COHORTS_SQL).map((r) => ({
      cohort_week: String(r.cohort_week),
      app_id: String(r.app_id),
      asc_app_id: str(r.asc_app_id),
      installs: num(r.installs),
      activated_7d: num(r.activated_7d),
      paywall_7d: num(r.paywall_7d),
      purchased_30d: num(r.purchased_30d),
      retained_d1: num(r.retained_d1),
      retained_d7: num(r.retained_d7),
      retained_d30: num(r.retained_d30),
      complete: cohortComplete(String(r.cohort_week), today),
    }));
    capture.apps = apps;
    capture.rows = { apps: apps.length, daily_app_steps: steps.length, cohorts: cohorts.length };
    capture.last_success_at = checked;
    capture.state = steps.length === 0 && cohorts.length === 0 ? "no_rows" : "ok";
    return { capture, steps, cohorts };
  } catch (error) {
    capture.errors.push(error instanceof Error ? error.message : String(error));
    return { capture, steps: [], cohorts: [] };
  }
}

function writeAtomic(path: string, body: string) {
  const tmp = `${path}.tmp-${process.pid}`;
  writeFileSync(tmp, body);
  renameSync(tmp, path);
}

export function writeOutputs(dir: string, result: ReadResult): string[] {
  mkdirSync(dir, { recursive: true });
  const written: string[] = [];
  if (result.capture.state === "ok") {
    const jsonl = (rows: unknown[]) => rows.map((r) => JSON.stringify(r)).join("\n") + (rows.length ? "\n" : "");
    if (result.steps.length > 0) {
      writeAtomic(join(dir, "daily-app-steps.jsonl"), jsonl(result.steps));
      written.push("daily-app-steps.jsonl");
    }
    // The read succeeded, so no cohort means no real one (test installs are left out): write the empty file
    // rather than keep cohorts from an earlier read.
    writeAtomic(join(dir, "cohorts.jsonl"), jsonl(result.cohorts));
    written.push("cohorts.jsonl");
  }
  writeAtomic(join(dir, "capture.json"), `${JSON.stringify(result.capture, null, 2)}\n`);
  written.push("capture.json");
  return written;
}

export function cfRunner(cf = "cf"): Runner {
  const scratch = mkdtempSync(join(tmpdir(), "app-funnel-bridge-"));
  process.on("exit", () => rmSync(scratch, { recursive: true, force: true }));
  let n = 0;
  return (method, path, body) => {
    const args = ["api", method, path];
    if (body !== undefined) {
      const file = join(scratch, `body-${n++}.json`);
      writeFileSync(file, JSON.stringify(body));
      args.push(file);
    }
    const out = spawnSync(cf, args, { encoding: "utf8", timeout: 60_000 });
    if (out.status !== 0) throw new Error(`cf api ${method} ${path.split("?")[0].replace(/[0-9a-f]{32}/g, "<id>")} exited ${out.status}`);
    try {
      return JSON.parse(out.stdout);
    } catch {
      throw new Error(`cf api ${method} returned no JSON`);
    }
  };
}

function previousSuccess(dir: string): string | null {
  try {
    const prior = JSON.parse(readFileSync(join(dir, "capture.json"), "utf8")) as Capture;
    return prior.last_success_at ?? null;
  } catch {
    return null;
  }
}

if (import.meta.main) {
  const home = process.env.COMPOUND_HOME ?? join(homedir(), ".compound");
  const dir = join(home, "private", "metrics", "raw", "app-funnel");
  const apply = process.argv.includes("--apply");
  const zoneAt = process.argv.indexOf("--zone");
  const zone = zoneAt >= 0 ? (process.argv[zoneAt + 1] ?? "") : (process.env.APP_FUNNEL_ZONE ?? "");
  const result = readAppFunnel(cfRunner(process.env.APP_FUNNEL_CF ?? "cf"), new Date(), zone, previousSuccess(dir));
  const written = apply ? writeOutputs(dir, result) : [];
  console.log(JSON.stringify({ state: result.capture.state, rows: result.capture.rows, errors: result.capture.errors, apply, written }, null, 2));
  if (result.capture.state === "error") process.exit(1);
}
