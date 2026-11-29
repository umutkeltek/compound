import assert from "node:assert/strict";
import { installProjectionDiskProbe, runProjectionDiskProbe } from "./projection-cache-invalidation.selftest.mjs";
import { existsSync } from "node:fs";
import { chmod, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

const scratch = await mkdtemp(join(tmpdir(), "compound-projection-timeout-"));
const bin = join(scratch, "compound-stub");

await writeFile(
  bin,
  `#!/usr/bin/env bun
import { existsSync, openSync, closeSync } from "node:fs";
import { join } from "node:path";

const probe = process.argv[3] ?? "";
if (probe.startsWith("overlap-")) {
  const started = join(process.env.RUN_JSON_OVERLAP_DIR, probe + "-started");
  let first;
  try { first = openSync(started, "wx"); } catch (error) {
    if (error.code !== "EEXIST") throw error;
  }
  if (first !== undefined) {
    closeSync(first);
    while (!existsSync(started + "-release")) await Bun.sleep(5);
    if (probe === "overlap-old-failure") process.exit(7);
    console.log(JSON.stringify({ marker: "old" }));
  } else {
    console.log(JSON.stringify({ marker: "new" }));
  }
  process.exit(0);
}
if (process.argv[2] !== "timeout-escalation") {
  console.error("unexpected stub command");
  process.exit(2);
}
await Bun.sleep(120);
console.log(JSON.stringify({
  generated_at: new Date().toISOString(),
  marker: "extended-caller-succeeded",
  probe: process.argv[3] ?? "",
}));
`,
  "utf8",
);
await chmod(bin, 0o755);

process.env.RUN_JSON_OVERLAP_DIR = scratch;
process.env.COMPOUND_BIN = bin;
process.env.COMPOUND_HOME = join(scratch, "home");
// invalidateRunJsonCache() deletes the disk tier: point it at a fixture-owned
// folder so the smoke never deletes the operator console's real cache.
process.env.COMPOUND_CONSOLE_CACHE_DIR = join(scratch, "console-cache");

try {
  const diskProbe = installProjectionDiskProbe();
  const api = await import("../src/lib/compound.ts");
  await runProjectionDiskProbe(api, diskProbe);
  for (const probe of ["overlap-old-success", "overlap-old-failure", "overlap-old-fresh"]) {
    const argv = ["timeout-escalation", probe];
    const oldFresh = probe === "overlap-old-fresh";
    const old = oldFresh
      ? api.runProjectionFresh(argv, { timeoutMs: 5_000 })
      : api.runProjection(argv, { timeoutMs: 5_000 });
    const started = join(scratch, probe + "-started");
    try {
      const deadline = performance.now() + 2_500;
      while (!existsSync(started) && performance.now() < deadline) await Bun.sleep(5);
      assert.ok(existsSync(started), "the older read must be in progress");
      const newer = await api.runProjection(argv, { timeoutMs: 6_000 });
      assert.equal(newer.value?.marker, "new");
    } finally {
      await writeFile(started + "-release", "ok");
      await old;
    }
    if (oldFresh) assert.equal((await old).status, "unreachable", "a superseded owner read is no longer current");
    const latest = await api.runProjection(argv, { timeoutMs: 6_000 });
    assert.equal(latest.value?.marker, "new", "older completions cannot republish their cached values");
    assert.equal(latest.status, "live", "an older failure cannot mark the newest success stale");
  }
  const { runProjectionTimeoutSelfTest } = await import("../src/lib/projection-timeout.selftest.ts");
  const result = await runProjectionTimeoutSelfTest();
  assert.equal(result.ok, true);
  // The read-queue cases run as their own bun process, not an import: they
  // pin COMPOUND_HOME and COMPOUND_BIN at import, the read cache lives on
  // globalThis, they move Date.now, and this smoke replaces node:fs/promises.
  // One process would let either side's state leak into the other. The cases
  // make their own scratch folder and cache folder (COMPOUND_CONSOLE_CACHE_DIR).
  const cases = Bun.spawn([process.execPath, join(import.meta.dir, "read-queue-cases.mjs")], {
    stdout: "inherit",
    stderr: "inherit",
    env: process.env,
  });
  assert.equal(await cases.exited, 0, "read-queue cases failed (output above)");
  console.log(`projection-timeout-smoke ok: ${result.details}; read-queue cases ok`);
} finally {
  await rm(scratch, { recursive: true, force: true });
}
