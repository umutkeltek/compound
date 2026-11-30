import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

import { adsProjectionArgs } from "../src/lib/ads";
import { DIRECTOR_PROPOSE_ARGS } from "../src/lib/compound";
import { consoleReadArgv } from "../src/lib/console-read-argv";
import { decisionPreviewArgv, resolveReviewResolutionAction } from "../src/lib/decision-execute";
import { REGISTRY } from "../src/lib/decision-registry";
import { DOORS } from "../src/lib/doors";
import { GENERIC_ACTION_ALLOWLIST, resolveGenericActionFromProjection } from "../src/lib/generic-actions";
import { authorityAction } from "../src/lib/generic-actions.selftest";
import { campaignViewArgs } from "../src/lib/visual-campaigns";

const workId = "work_fixture";
const candidateId = "cand_fixture";
const reviewFile = "fixture.review.yaml";
const rationale = "Recorded fixture evidence";
const fixtureTime = "2026-01-01T12:00:00Z";

function readCommands() {
  const inputs = {
    campaignAsset: [[workId, "0", "1"]],
    coordination: [[], ["fixture-actor"]],
    executorsWorktrees: [["/fixture/repo"]],
    memoryCandidates: [[], ["parked"]],
    memoryGraph: [[candidateId, 20]],
    promotedMemorySince: [[fixtureTime]],
    reviews: [[], ["job-health"]],
    routeEvidence: [[], [100]],
    streamFollow: [[42]],
    systemLineage: [[candidateId]],
    workShow: [[workId]],
    workbench: [[], [100], [500]],
  };

  const commands = Object.entries(consoleReadArgv).flatMap(([key, build]) => {
    assert.ok(build.length === 0 || inputs[key], `Missing argument examples for ${key}`);
    return (inputs[key] ?? [[]]).map((args) => build(...args));
  });
  for (const product of [undefined, "fixture-product"]) {
    for (const platform of [undefined, "other"]) {
      commands.push(adsProjectionArgs({ product, platform }));
    }
  }
  return [...commands, ...DOORS.map((door) => door.argv), DIRECTOR_PROPOSE_ARGS, campaignViewArgs(workId)];
}

function decisionCommands() {
  const proposal = "clp_fixture";
  const expectedRevision = "fixture-hash";
  const selected = {
    selected_lease: { by: "fixture-actor" },
    execution_selection: { launch_profile_id: "fixture-profile", harness: "codex" },
    git_delivery: { target_worktree_root: "fixture-repo" },
  };
  const projectedResume = ["compound", "capability", "lifecycle-review", "--proposal", proposal,
    "--expected-hash", expectedRevision, "--decision", "open_work", "--rationale", rationale,
    "--actor", "fixture-actor", "--json"];
  const option = (value, item = {}, fields = {}, itemId = workId) => ({ option: value, item, fields, itemId });
  const cases = {
    "capability-lifecycle-proposals": [
      option("open_work", {}, { rationale }, proposal),
      option("defer", {}, { rationale, defer_until: fixtureTime }, proposal),
      option("resume_open_work", { actions: [{ id: "resume_open_work", argv: projectedResume }] }, {}, proposal),
    ],
    "autonomy-grant-mint": [option("grant")],
    "source-control-cleanup": [option("parked", { extra_paths: [reviewFile] }, { rationale }, "scr_fixture")],
    "job-health": [option("parked", { extra_paths: [reviewFile] }, { rationale }, "job_fixture")],
    "external-repo-intake": [option("keep_needs_review", {
      actions: [{ argv: ["compound", "capability", "external-intake-review", reviewFile] }],
    })],
    "work-advance": [
      option("ready", { state: "admitted" }),
      option("completed", { state: "verifying" }),
      option("failed", { state: "verifying" }, { summary: rationale, move_type: "control_plane_repair" }),
      option("cancelled", { state: "verifying" }, { summary: rationale }),
    ],
    "work-continue": [option("continue"), option("continue", {}, { actor: "fixture-actor" })],
    "work-selected-continue": [
      option("continue", { ...selected, state: "claimed" }),
      option("resume", { ...selected, state: "verifying" }),
    ],
    "work-dispatch": [option("dispatch_step"), option("dispatch_step", {}, { actor: "fixture-actor" })],
    "memory-adjudicate": [
      option("park", {}, {}, candidateId),
      option("promote", {}, {}, candidateId),
      option("promote", {}, { basis: "decision_record" }, candidateId),
      option("promote", { promotion_basis: "runtime_proof" }, {}, candidateId),
    ],
    "standing-law-candidate": [option("park", {}, {}, candidateId)],
    "panel-apply": [option("apply", {}, {}, "prun_fixture")],
    "panel-verdict-record-group": [
      option("record", {}, {}, "panel-verdicts|prun_fixture|needs_human"),
      option("record", {}, { rationale, reviewed_by: "operator-fixture" }, "panel-verdicts|prun_fixture|needs_trial"),
    ],
    "route-promotions": [option("record_hold", {
      json_path: "fixture-review.json", recommendation: "hold_insufficient_evidence",
    }, { rationale }, "route_promotion_fixture")],
    source: [option("intake_plan", {}, {}, "sicard_fixture")],
  };

  assert.deepEqual(Object.keys(cases).sort(), Object.keys(REGISTRY).filter((area) => REGISTRY[area].buildArgv).sort());
  return Object.entries(cases).flatMap(([area, areaCases]) => {
    const spec = REGISTRY[area];
    return areaCases.flatMap((ctx) => {
      const item = { id: ctx.itemId, ...ctx.item };
      const argv = spec.buildArgv({ ...ctx, item, expectedRevision });
      assert.ok(argv?.length, `No argv for ${area}/${ctx.option}`);
      const options = spec.optionsFor?.(item) ?? spec.options;
      const display = options.flatMap(({ argv }) => argv?.length ? [argv] : []);
      const preview = spec.previewArgv?.(item);
      return [argv, ...display, ...(preview ? [preview] : []), ...(spec.supportsPreview ? [decisionPreviewArgv(argv)] : [])];
    });
  });
}

function projectedCommands() {
  const cases = {
    "job-health": ["record_job_health_review", ["authority", "job-health-review", reviewFile]],
    "source-control-cleanup": ["record_source_control_cleanup_review", ["authority", "dirty-review", reviewFile,
      "--expected-source-digest", `sha256:${"a".repeat(64)}`]],
    "observation-candidates": ["plan_observation_lens_review", ["panel", "plan", "--target-kind", "capability_observation",
      "--target", "obs_fixture", "--domain", "reasoning-lenses", "--task", "Review fixture observation", "--json"]],
    "decision-candidates": ["plan_decision_candidate_review", ["panel", "plan", "--target-kind", "decision_candidate",
      "--target", candidateId, "--domain", "reasoning-lenses", "--task",
      "review falsifier, review trigger, source ownership, and second-order effects", "--supervised", "--max-items", "1", "--json"]],
    "route-promotions": ["route_promotion_record", ["route", "promotion-record", "--review", "fixture-review.json"]],
    "panel-verdicts": ["panel_verdict_record_member", ["panel", "verdict-record", "--review", "fixture-review.json", "--reviewed-by", "operator"]],
    "lease-hygiene": ["lease-hygiene.sweep", ["home", "archive-history", "--kind", "lease"]],
    "skill-surfacing": ["skill-surfacing.import", ["capability", "import-surfacing-misses", "fixture.json"]],
    "harness-edit-proposals": ["harness-edit.whitelist", ["authority", "harness-edit-review", "fixture.json", "--decision", "whitelist", "--json"]],
    "product-hypotheses": ["product_hypothesis_approve", ["product", "hypothesis-approve", "hyp_draft_fixture"]],
  };
  assert.deepEqual(Object.keys(cases).sort(), Object.keys(GENERIC_ACTION_ALLOWLIST).sort());
  return Object.entries(cases).map(([area, [id, argv]]) => {
    const action = authorityAction({ id, argv: ["compound", ...argv] });
    const item = { id: "review_fixture", candidate_id: candidateId, actions: [action] };
    const result = resolveGenericActionFromProjection({ items: [item] }, area, item.id, id, rationale);
    assert.ok(result.ok, result.rejection?.message);
    return result.action.argv;
  });
}

function reviewResolutionCommands() {
  const area = "fixture-area";
  const expectedRevision = `review-resolution-v2:sha256:${"a".repeat(64)}`;
  const item = { id: "review_fixture", area, review_resolution_revision: expectedRevision };
  const read = { status: "live", value: { items: [item] }, error: null };
  return ["review_resolution_park", "review_resolution_dismiss"].map((actionId) => {
    const result = resolveReviewResolutionAction(actionId, item.id, rationale, { area, expectedRevision, read });
    assert.ok(result?.ok, result?.rejection?.message);
    return result.action.argv;
  });
}

function launchCommands() {
  const { scripts } = JSON.parse(readFileSync(new URL("../package.json", import.meta.url), "utf8"));
  return Object.values(scripts).filter((script) => script.startsWith("go run ../cmd/compound "))
    .map((script) => script.trim().split(/\s+/).slice(3));
}

export function consoleArgvFixture() {
  const commands = [...readCommands(), ...decisionCommands(), ...projectedCommands(),
    ...reviewResolutionCommands(), ...launchCommands()];
  return `[\n${[...new Set(commands.map((argv) => JSON.stringify(argv)))].sort().map((argv) => `  ${argv}`).join(",\n")}\n]\n`;
}

if (import.meta.main) process.stdout.write(consoleArgvFixture());
