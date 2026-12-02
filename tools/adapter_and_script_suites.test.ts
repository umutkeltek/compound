import "./test_timeout.ts";
import { expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { resolve } from "node:path";

const suites = [
  ["desktop archive", "python3", "-I", "-B", "scripts/test_desktop_compound_zip.py"],
  ["native account pool", "python3", "-I", "-B", "adapters/native-account-pool/tests/test_launch.py"],
  ["lane installer", "sh", "adapters/_lib/install-lane.test.sh"],
  ["OpenCode adapter", process.execPath, "test", "./adapters/opencode"],
  ["release acceptance", "node", "--test", "scripts/installed-release-acceptance.test.mjs"],
];

for (const [name, program, ...args] of suites) {
  test(name, () => {
    const result = spawnSync(program, args, {
      cwd: resolve(import.meta.dir, ".."),
      encoding: "utf8",
      timeout: 120_000,
    });
    expect(result.error, result.error?.message).toBeUndefined();
    expect(result.status, result.stdout + result.stderr).toBe(0);
  }, 125_000);
}
