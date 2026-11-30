import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "bun:test";

import { consoleArgvFixture } from "../../scripts/console-argv.mjs";

test("the CLI argument fixture matches the console builders", () => {
  const committed = readFileSync(new URL("./console-argv.fixture.json", import.meta.url), "utf8").split("\n");
  const actual = consoleArgvFixture().split("\n");
  const firstDifference = actual.findIndex((line, index) => line !== committed[index]);
  assert.ok(firstDifference === -1 && actual.length === committed.length,
    `Console argv fixture changed.\nCommitted: ${committed[firstDifference] ?? "(end of file)"}\nCurrent: ${actual[firstDifference] ?? "(end of file)"}\n` +
    "Regenerate with: cd console && bun scripts/console-argv.mjs > src/lib/console-argv.fixture.json");
});
