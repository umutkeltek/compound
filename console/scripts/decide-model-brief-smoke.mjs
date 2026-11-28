/**
 * Executes (not just typechecks) `decide-model-brief.selftest.ts` — the
 * decision-brief console falsifiers (scan-every-member, invalid-brief
 * rejection, frozen unbriefed card, copy-only argv, owner action boundaries,
 * and generic confirmation contracts). Runs under `bun`:
 * decide-model.ts resolves `@/lib/...` path aliases, which plain
 * `node --experimental-strip-types` cannot (same reason as
 * generic-actions-smoke.mjs).
 */
import assert from "node:assert/strict";
import { buildRoutePromotionModel } from "../src/lib/routing.ts";
import { runDecideModelBriefSelfTest } from "../src/lib/decide-model-brief.selftest.ts";

const dates = [1, 2, 3, 4, 5, 6].map((day) => `2024-01-0${day}T00:00:00Z`);
const group = (key, fields) => ({ key, area: "route-promotions", band: "needs_you", ...fields });
const reviews = {
  items: [
    { review_id: "first", created_at: dates[0] },
    { review_id: "first", created_at: dates[5] },
    { id: "second", review_id: "unused", created_at: dates[2] },
  ],
  groups: [
    group("group-dates", { created_at: dates[3], oldest_created_at: dates[0] }),
    group("member-order", { item_ids: ["missing", "first", "second"] }),
    group("legacy-id", { item_ids: ["first"] }),
    group("explicit-sample", { sample: { id: "explicit", created_at: dates[1] }, item_ids: ["second"] }),
    group("missing-member", { item_ids: ["unused"], created_at: dates[4] }),
  ],
};
const routeGroups = buildRoutePromotionModel(reviews, null).needsYou;
assert.deepEqual(
  routeGroups.map(({ key, sampleId, createdAt }) => [key, sampleId, createdAt]),
  [
    ["explicit-sample", "explicit", dates[1]],
    ["member-order", "first", dates[2]],
    ["group-dates", "group-dates", dates[0]],
    ["missing-member", "missing-member", dates[4]],
    ["legacy-id", "first", dates[5]],
  ],
);

const result = runDecideModelBriefSelfTest();
for (const line of result.details) {
  console.log(line);
}

if (!result.ok) {
  console.error("decide-model-brief smoke FAILED");
  process.exit(1);
}

console.log(
  "decide-model-brief smoke ok: briefs, owner boundaries, and generic confirmation contracts are pinned",
);
