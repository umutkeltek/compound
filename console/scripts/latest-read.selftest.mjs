import assert from "node:assert/strict";
import { createLatestRead } from "../src/lib/latest-read.ts";

const reader = createLatestRead();
const commits = [];
const fail = (error) => commits.push(error);
const commit = (value) => commits.push(value);
let oldSignal;
let finishOld;
let failReplaced;
let finishCurrent;
const oldRead = reader.run((signal) => {
  oldSignal = signal;
  return new Promise((resolve) => { finishOld = resolve; });
}, commit, fail);
const rejectedRead = reader.run(() => new Promise((_, reject) => { failReplaced = reject; }), commit, fail);
const currentRead = reader.run(() => new Promise((resolve) => { finishCurrent = resolve; }), commit, fail);
assert.equal(oldSignal.aborted, true, "superseding a lens read must abort the old transport");
finishOld("old graph");
failReplaced(new Error("old error"));
await Promise.all([oldRead, rejectedRead]);
assert.equal(reader.pending, true, "obsolete completions must not clear the current read");
assert.deepEqual(commits, []);
finishCurrent("current graph");
await currentRead;
assert.equal(reader.pending, false);
assert.deepEqual(commits, ["current graph"]);

let finishBeforeMutation;
const preMutationRead = reader.run(() => new Promise((resolve) => { finishBeforeMutation = resolve; }), commit, fail);
reader.cancel();
await reader.run(async () => ({ connected: false }), commit, fail);
finishBeforeMutation({ connected: true });
await preMutationRead;
assert.deepEqual(commits, ["current graph", { connected: false }], "a pre-revoke read must not resurrect the revoked connection");
await reader.run(async () => { throw new Error("current failure"); }, commit, fail);
assert.equal(commits.at(-1).message, "current failure");
