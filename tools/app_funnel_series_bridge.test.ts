import "./test_timeout.ts";
import { afterAll, describe, expect, test } from "bun:test";
import { Database } from "bun:sqlite";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { COHORTS_SQL, STEPS_SQL, cohortComplete, readAppFunnel, writeOutputs, type Runner } from "./app_funnel_series_bridge.ts";
import { createTestTempScope } from "./test_support.ts";

const temporary = createTestTempScope();
afterAll(() => temporary.cleanup());
const now = new Date("2026-03-20T04:00:00Z");
const ok = (result: unknown) => ({ success: true, errors: [], result });

function fakeCloudflare(opts: { database?: boolean; steps?: Record<string, unknown>[]; cohorts?: Record<string, unknown>[] }) {
  const calls: { method: string; path: string; body?: unknown }[] = [];
  const run: Runner = (method, path, body) => {
    calls.push({ method, path, body });
    if (path.startsWith("/zones")) return ok([{ name: "funnel.example", account: { id: "acct" } }]);
    if (path.includes("/d1/database?")) return ok(opts.database === false ? [] : [{ name: "app-funnel", uuid: "db1" }]);
    const sql = String((body as { sql?: string })?.sql ?? "");
    if (sql.includes("FROM apps")) return ok([{ results: [{ app_id: "a", name: "Example", asc_app_id: "900000001", model: "one_time", events_enabled: 0 }] }]);
    if (sql === STEPS_SQL) return ok([{ results: opts.steps ?? [] }]);
    if (sql === COHORTS_SQL) return ok([{ results: opts.cohorts ?? [] }]);
    return { success: false, errors: [{ message: "unexpected" }] };
  };
  return { run, calls };
}

describe("app-funnel bridge", () => {
  test("a missing database writes only its state, never zero rows", () => {
    const dir = join(temporary.dir("bridge-missing"), "app-funnel");
    const result = readAppFunnel(fakeCloudflare({ database: false }).run, now, "funnel.example");
    expect(result.capture.state).toBe("database_missing");
    expect(writeOutputs(dir, result)).toEqual(["capture.json"]);
    expect(existsSync(join(dir, "daily-app-steps.jsonl"))).toBe(false);
    expect(existsSync(join(dir, "cohorts.jsonl"))).toBe(false);
  });

  test("an empty database says no_rows and keeps earlier rows untouched", () => {
    const dir = join(temporary.dir("bridge-empty"), "app-funnel");
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "daily-app-steps.jsonl"), "earlier\n");
    const result = readAppFunnel(fakeCloudflare({}).run, now, "funnel.example");
    expect(result.capture.state).toBe("no_rows");
    expect(result.capture.apps[0]).toEqual({ app_id: "a", name: "Example", asc_app_id: "900000001", model: "one_time", events_enabled: false });
    writeOutputs(dir, result);
    expect(readFileSync(join(dir, "daily-app-steps.jsonl"), "utf8")).toBe("earlier\n");
  });

  test("rows land with their app id and store id, cohorts say when they are complete", () => {
    const dir = join(temporary.dir("bridge-ok"), "app-funnel");
    const fake = fakeCloudflare({
      steps: [{ date: "2026-03-18", app_id: "a", asc_app_id: "900000001", step: "first_open", installs: 4, events: 4 }],
      cohorts: [
        { cohort_week: "2026-01-05", app_id: "a", asc_app_id: "900000001", installs: 9, activated_7d: 3, paywall_7d: 2, purchased_30d: 1, retained_d1: 5, retained_d7: 2, retained_d30: 1 },
        { cohort_week: "2026-03-16", app_id: "a", asc_app_id: "900000001", installs: 4, activated_7d: 1, paywall_7d: 0, purchased_30d: 0, retained_d1: 1, retained_d7: 0, retained_d30: 0 },
      ],
    });
    const result = readAppFunnel(fake.run, now, "funnel.example");
    expect(result.capture.state).toBe("ok");
    expect(result.capture.rows).toEqual({ apps: 1, daily_app_steps: 1, cohorts: 2 });
    expect(result.cohorts.map((c) => c.complete)).toEqual([true, false]);
    expect(writeOutputs(dir, result)).toEqual(["daily-app-steps.jsonl", "cohorts.jsonl", "capture.json"]);
    const step = JSON.parse(readFileSync(join(dir, "daily-app-steps.jsonl"), "utf8").trim());
    expect(step).toEqual({ date: "2026-03-18", app_id: "a", asc_app_id: "900000001", step: "first_open", installs: 4, events: 4 });
    expect(fake.calls.filter((c) => c.method === "POST").every((c) => c.path === "/accounts/acct/d1/database/db1/query")).toBe(true);
  });

  test("an API failure is an error state with the reason and keeps the last success", () => {
    const run: Runner = () => ({ success: false, errors: [{ message: "Authentication error" }] });
    const result = readAppFunnel(run, now, "funnel.example", "2026-03-19T04:00:00Z");
    expect(result.capture.state).toBe("error");
    expect(result.capture.errors[0]).toContain("Authentication error");
    expect(result.capture.last_success_at).toBe("2026-03-19T04:00:00Z");
  });

  test("no configured zone is an error that names the missing setting", () => {
    const result = readAppFunnel(fakeCloudflare({}).run, now, " ");
    expect(result.capture.state).toBe("error");
    expect(result.capture.errors[0]).toContain("APP_FUNNEL_ZONE");
  });

  test("a cohort is complete only after its last install day plus 30 days", () => {
    expect(cohortComplete("2026-02-09", "2026-03-17")).toBe(false);
    expect(cohortComplete("2026-02-09", "2026-03-18")).toBe(true);
  });
  test("weekly cohorts leave out the installs listed as test installs", () => {
    const db = new Database(":memory:");
    db.run("CREATE TABLE apps (app_id TEXT PRIMARY KEY, asc_app_id TEXT)");
    db.run(`CREATE TABLE installs (app_id TEXT NOT NULL, install_id TEXT NOT NULL, install_day TEXT NOT NULL,
      activated_at TEXT, first_paywall_at TEXT, first_purchase_at TEXT, env TEXT, PRIMARY KEY (app_id, install_id))`);
    db.run("CREATE TABLE install_days (app_id TEXT NOT NULL, install_id TEXT NOT NULL, day TEXT NOT NULL)");
    db.run("CREATE TABLE test_installs (app_id TEXT NOT NULL, install_id TEXT NOT NULL, PRIMARY KEY (app_id, install_id))");
    db.run("CREATE VIEW install_classification AS SELECT i.app_id, i.install_id, CASE WHEN t.install_id IS NULL AND i.env='production' THEN 'customer' ELSE 'unclassified' END AS install_class FROM installs i LEFT JOIN test_installs t ON i.app_id=t.app_id AND substr(i.install_id,1,36)=t.install_id");
    db.run("INSERT INTO apps VALUES ('a', '900000001')");
    db.run("INSERT INTO installs VALUES ('a', 'real', '2026-03-17', NULL, NULL, NULL, 'production'), ('a', 'tester', '2026-03-17', '2026-03-17T10:00:00Z', '2026-03-17T10:01:00Z', NULL, 'production')");
    for (const env of ["sandbox", "xcode", null]) {
      const id = env ?? "unresolved";
      db.run("INSERT INTO installs VALUES ('a', ?, '2026-03-17', '2026-03-18', NULL, NULL, ?)", [id, env]);
      db.run("INSERT INTO install_days VALUES ('a', ?, '2026-03-18')", [id]);
    }
    db.run("INSERT INTO install_days VALUES ('a', 'tester', '2026-03-18')");
    db.run("INSERT INTO installs VALUES ('a', '00000000-0000-4000-8000-000000000001:production', '2026-03-17', NULL, NULL, NULL, 'production')");
    db.run("INSERT INTO test_installs VALUES ('a','00000000-0000-4000-8000-000000000001')");
    db.run("INSERT INTO test_installs VALUES ('a', 'tester')");
    expect(db.query(COHORTS_SQL).all()).toEqual([
      { app_id: "a", asc_app_id: "900000001", cohort_week: "2026-03-16", installs: 1, activated_7d: 0, paywall_7d: 0, purchased_30d: 0, retained_d1: 0, retained_d7: 0, retained_d30: 0 },
    ]);
    db.close();
  });
  test("a read with steps but no real cohort empties the cohort file instead of keeping old test rows", () => {
    const dir = join(temporary.dir("bridge-no-cohorts"), "app-funnel");
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "cohorts.jsonl"), "{\"old\":\"test install cohort\"}\n");
    const fake = fakeCloudflare({ steps: [{ date: "2026-03-18", app_id: "a", asc_app_id: "900000001", step: "first_open", installs: 0, events: 0 }] });
    const result = readAppFunnel(fake.run, now, "funnel.example");
    expect(result.capture.state).toBe("ok");
    expect(writeOutputs(dir, result)).toContain("cohorts.jsonl");
    expect(readFileSync(join(dir, "cohorts.jsonl"), "utf8")).toBe("");
  });
});
