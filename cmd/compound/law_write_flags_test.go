package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestLaw_WriteCommands_NeverIgnoreAFlag(t *testing.T) {
	manifest, err := os.ReadFile(filepath.Join(initializedTestHome(t), home.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		command string
		args    string
	}{
		{"activity disable", "--work work_fixture"},
		{"activity drain", "--spool spool --work work_fixture"},
		{"activity enable", "--work work_fixture"},
		{"activity status", ""},
		{"activity sweep", ""},
		{"architecture doctor", ""},
		{"authority fixture", ""},
		{"authority harness-edit-review", "fixture.json --decision reject --rationale fixture"},
		{"authority import", "fixture.yaml"},
		{"authority job-health-review", "fixture.yaml --decision parked --rationale fixture"},
		{"bench compare", "--before fixture.json --after fixture.json"},
		{"bench convert acceptance", "--in fixture.json --out output.json"},
		{"bench convert golden", "--in fixture.json --out output.json"},
		{"bench run", "--suite fixture.yaml"},
		{"capability add", "fixture skill fixture --triggers fixture"},
		{"capability authority", ""},
		{"capability compact", "--yes"},
		{"capability consume", ""},
		{"capability consume-receipts", ""},
		{"capability evaluation-plan", "fixture.json --capability fixture"},
		{"capability evaluation-review", "fixture.yaml"},
		{"capability external-intake", "--source-list fixture.yaml"},
		{"capability external-intake-evaluation-plan", "--source-list fixture.yaml --repo fixture"},
		{"capability external-intake-import-reviewed", "--source-list fixture.yaml"},
		{"capability external-intake-review", "fixture.yaml"},
		{"capability external-intake-review-plan", "--source-list fixture.yaml"},
		{"capability import-agent-lanes", "--registry fixture.ts --overlay fixture.json"},
		{"capability import-connections", ""},
		{"capability import-evaluations", "fixture.json"},
		{"capability import-gateway", "fixture.json"},
		{"capability import-skills", "fixture.yaml"},
		{"capability import-skills --dry-run", "--brain-recipe-dir empty"},
		{"capability import-surfacing-misses", "fixture.json"},
		{"capability import-topology", "fixture.yaml"},
		{"capability list", ""},
		{"capability observe", "fixture --signal missed_when --context fixture"},
		{"capability outbound-distribution-dry-run-receipt", "--verdict-review fixture.json --adapter-output fixture.json"},
		{"capability outbound-distribution-dry-run-review", "fixture.yaml"},
		{"capability outbound-distribution-plan", "--task fixture"},
		{"capability outbound-distribution-verdict-plan", "--task t --product fixture --change-event fixture --hypothesis fixture --observation-window 7d --dry-run-receipt fixture"},
		{"capability outbound-distribution-verdict-review", "fixture.yaml"},
		{"capability reachability", ""},
		{"capability resolve", "fixture"},
		{"capability retire", "fixture"},
		{"capability skill-candidate-decision", "fixture.yaml"},
		{"capability skill-candidate-review", "fixture"},
		{"capability skill-plan", "--candidate fixture"},
		{"capability skill-source-doctor", "fixture.yaml"},
		{"capability surface", "fixture"},
		{"capability tool-boundary-doctor", ""},
		{"capability usage", ""},
		{"capture", "--source fixture --text body"},
		{"contract compile", "--harness codex --repo-kind generic --task fixture"},
		{"contract import-hooks", "--codex-hooks-json fixture.json"},
		{"corpus configure", "--file fixture.yaml"},
		{"corpus doctor", "--lane fixture"},
		{"decisions authority", ""},
		{"decisions candidate-plan", "--candidate cand_fixture"},
		{"decisions doctor", ""},
		{"decisions import", ""},
		{"decisions record", "--kind ruling --id sample --title sample --reviewed-by operator"},
		{"decisions repair-apply", "--plan fixture.json"},
		{"decisions repair-plan", "--policy-dir empty"},
		{"decisions show", "sample"},
		{"decisions source-doctor", "--template fixture"},
		{"decisions standing-law", ""},
		{"distiller doctor", ""},
		{"distiller eval-plan", "--candidate fixture"},
		{"distiller import-conversation-mining", "fixture.json"},
		{"distiller import-session-lenses", "fixture.json"},
		{"distiller improvement-plan", "--candidate fixture"},
		{"distiller request", "--trace-ref fixture --record"},
		{"distiller rule-plan", "--candidate fixture"},
		{"distiller run", "fixture.json"},
		{"distiller taste-plan", "--candidate fixture"},
		{"envelope kinds", ""},
		{"envelope validate", "fixture.json"},
		{"event-store rebaseline", ""},
		{"experiential-smoke", "--write-baseline --baseline fixture.json"},
		{"finding doctor", ""},
		{"harness browser-profiles", ""},
		{"harness browser-profiles doctor", ""},
		{"harness executors", ""},
		{"harness fixture", ""},
		{"harness list", ""},
		{"harness observe", ""},
		{"harness permission-mode", "--harness codex"},
		{"home backup", "--target output.tar.gz"},
		{"home export", "--target output.tar.gz"},
		{"home init", ""},
		{"home restore", "seed.tar.gz --target restored"},
		{"land-lease acquire", "--holder fixture"},
		{"land-lease release", "--holder fixture"},
		{"land-lease status", ""},
		{"land-lease steal", "--holder fixture --reason fixture"},
		{"latent-tax plan", "--task-set fixture.json --arms fixture.json"},
		{"latent-tax report", "--run-index fixture.json"},
		{"latent-tax validate", "--task-set fixture.json --arms fixture.json"},
		{"memory adjudicate", "--pending --yes --limit 1"},
		{"memory adjudicate fixture", "--verdict park"},
		{"memory bakeoff init", "--queries fixture.json"},
		{"memory candidate", "fixture.json"},
		{"memory candidates", ""},
		{"memory canon", ""},
		{"memory confirmation", "cand_fixture --quote fixture --reviewed-by operator"},
		{"memory consumption", "--record"},
		{"memory digest-doctor", "fixture.md"},
		{"memory doctor", ""},
		{"memory engine-config", "--clear"},
		{"memory entity fold", "--apply"},
		{"memory entity list", ""},
		{"memory entity register", "fixture system"},
		{"memory entity resolve", "fixture"},
		{"memory evidence list", ""},
		{"memory evidence record", "--source-kind fixture --quote fixture"},
		{"memory fold", ""},
		{"memory graph", "fixture"},
		{"memory import-page", "fixture.md"},
		{"memory import-topics", "fixture.json"},
		{"memory observation", "--record"},
		{"memory observation legibility", ""},
		{"memory parity-freeze", "--from-journal --window-days 1 --control-report fixture.json"},
		{"memory patterns", ""},
		{"memory position", "fixture"},
		{"memory positions", ""},
		{"memory query", "fixture"},
		{"memory recall", "fixture"},
		{"memory relate", "fixture relates fixture-other"},
		{"memory render-harness-digest", "--harness codex"},
		{"memory show-output", "sha256:0000000000000000000000000000000000000000000000000000000000000000"},
		{"memory temperature", "--rebuild"},
		{"memory volatile-restore", "claim_fixture"},
		{"memory write-plan", "--candidate cand_fixture --target fixture.md"},
		{"orient", "--harness codex --repo-kind generic --task fixture"},
		{"product action-plan", "--product fixture --card fixture"},
		{"product action-work-plan", "--reviewed fixture.json --actor fixture"},
		{"product content-draft list", ""},
		{"product content-draft record", "--product fixture --platform x --text example --ttl 1h"},
		{"product content-queue apply", "--review fixture.yaml"},
		{"product content-queue plan", ""},
		{"product hypothesis-approve", "fixture --expected-effect fixture"},
		{"product hypothesis-plan", "--candidate fixture"},
		{"product observation-verdict-plan", "--verdict fixture.json"},
		{"product outbound-dry-run-plan", "--reviewed-receipt fixture.json"},
		{"product review-plan", "--hypothesis fixture --signal fixture"},
		{"product source-issue-plan", "--product fixture --issue fixture"},
		{"projection dashboard-read-model", "fixture.json --record-context"},
		{"projection doctor", "fixture.yaml --record-context"},
		{"route cost-doctor", "provider.jsonl --record"},
		{"route ev", "--capability-class classify-extract --deviation-lane fixture"},
		{"route import-provider-ledger", "provider.jsonl"},
		{"route outcome-review", "--receipt-id rec_fixture --record"},
		{"route plan", "--capability-class classify-extract"},
		{"route speed", ""},
		{"route speed list", ""},
		{"route speed observe", "--from probe.json"},
		{"run-attempt", ""},
		{"schema export", "receipt"},
		{"schema export --all", "--dir output"},
		{"schema list", ""},
		{"source observation-verdict-plan", "--verdict fixture.json"},
		{"system memory-graph", ""},
		{"work active-packet-proof", ""},
		{"work act", "work_fixture --intent fixture.json"},
		{"work action-plan", "work_fixture --move-type audit_only --receipt-outcome failed"},
		{"work admit-plan", "fixture.json"},
		{"work advance-plan", "work_fixture --to running"},
		{"work claim-plan", "work_fixture"},
		{"work close-plan", "work_fixture --outcome failed --move-type audit_only"},
		{"work collaborate", "work_fixture --actor fixture --idempotency-key fixture --body-ref sha256:fixture"},
		{"work collaborate body", "work_fixture ev_fixture --actor fixture"},
		{"work create-plan", "--work-id work_fixture --owner codex --predicate example"},
		{"work delivery-capture", "work_fixture --request fixture.json --by codex"},
		{"work import-packet", "fixture.md"},
		{"work leases", ""},
		{"work observe-run", "work_fixture --trace trace_fixture"},
		{"work proof-chain-doctor", ""},
		{"work reconcile-run-attempts", "work_fixture"},
		{"work reseal", ""},
		{"work review-card-plan", "fixture"},
		{"work run-attempt-link", "--attempt ratt_fixture --predecessor ratt_previous"},
		{"work salvage-plan", "work_fixture --branch fixture"},
		{"work set-aside begin", "work_fixture"},
		{"work set-aside end", "work_fixture"},
		{"work verifier-verdict", "work_fixture --tip 0000000000000000000000000000000000000000"},
		{"writeback gate", "fixture.json --record"},
		{"writeback no-promote", "--candidate cand_fixture --basis fixture --evidence evidence_fixture"},
	} {
		t.Run(test.command, func(t *testing.T) {
			t.Parallel()
			c := &clawCase{t: t}
			fallback, namedHome, scratch, userHome := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
			if test.command == "home init" {
				fallback = filepath.Join(scratch, "new-home")
			} else {
				c.write(filepath.Join(fallback, home.ManifestName), manifest)
			}
			base := strings.Fields(test.command + " " + test.args)
			before, namedBefore, scratchBefore := c.snapshot(fallback), c.snapshot(namedHome), c.snapshot(scratch)
			probes := []string{"--zz-unknown-flag", "--zz-unknown-flag=1", "--home=" + namedHome}
			if strings.HasPrefix(test.command, "harness browser-profiles") {
				probes = probes[:2]
			}
			for _, flag := range probes {
				args := append(base[:len(base):len(base)], flag)
				code, out := writeFlagCLI(c, scratch, userHome, fallback, args)
				c.unchanged(fallback, before, args, code, out)
				c.unchanged(namedHome, namedBefore, args, code, out)
				c.unchanged(scratch, scratchBefore, args, code, out)
				if line := rlawFirstLine(out); !rlawUsageRefusal(code, line, flag) {
					t.Errorf("%q lacked flag refusal: exit=%d first=%q", args, code, line)
				}
			}
		})
	}
}

func writeFlagCLI(c *clawCase, cwd, userHome, home string, args []string) (int, string) {
	c.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		c.fail("marshal CLI args: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIFlagSeamChild$")
	cmd.Dir = cwd
	cmd.Env = []string{
		"HOME=" + userHome,
		"PATH=" + cwd,
		"TMPDIR=" + os.TempDir(),
		"GOMAXPROCS=1",
		"COMPOUND_HOME=" + home,
		cliFlagSeamChildEnv + "=1",
		cliFlagSeamArgsEnv + "=" + base64.RawStdEncoding.EncodeToString(raw),
	}
	out, err := cmd.CombinedOutput()
	return c.exit(out, err)
}
