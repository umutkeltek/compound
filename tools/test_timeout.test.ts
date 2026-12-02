import "./test_timeout.ts";
import { expect, test } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

test("every tools test file takes the shared default time limit", () => {
  const dir = import.meta.dir;
  const missing = readdirSync(dir)
    .filter((name) => name.endsWith(".test.ts"))
    .filter((name) => !readFileSync(join(dir, name), "utf8").startsWith('import "./test_timeout.ts";\n'));
  expect(missing).toEqual([]);
});
