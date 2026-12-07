package work

import (
	"io"
	"strings"
	"testing"
)

const proofCheckArgsTestBase = "0123456789abcdef0123456789abcdef01234567"

func TestValidateProofCheckArgsRefusesUnknownFlagInEveryMode(t *testing.T) {
	for _, args := range []string{
		"--json --base main --work work_x --actor a:b --out /tmp/r.json --bogus-flag",
		"--bogus-flag",
		"--ci --json --base origin/main --out /tmp/r.json --bogus-flag",
		"--ci-console --bogus-flag",
		"--dry-run --json --base main --bogus-flag",
		"--recover-legacy-retained --work work_x --actor a:b --bogus-flag",
		"--timings --json --bogus-flag",
		"--timings --dev --window 5 --bogus-flag",
		"--dev --json --bogus-flag",
		"--presubmit --base " + proofCheckArgsTestBase + " --bogus-flag",
		"--presubmit --repo /tmp/r --base " + proofCheckArgsTestBase + " --work work_x --actor a:b --execution-timeout 4h --out /tmp/p.json --bogus-flag",
		"--json --base --bogus-flag",
		"--json -json",
		"--json --base=main",
		"--json --dev-mode",
		"--json stray",
	} {
		if err := ValidateProofCheckArgs(strings.Fields(args)); err == nil {
			t.Errorf("proof-check %s was accepted, want a refusal", args)
		}
	}
}

func TestValidateProofCheckArgsAcceptsDocumentedCommands(t *testing.T) {
	for _, args := range []string{
		"--json --base " + proofCheckArgsTestBase + " --work work_x --actor claude_code:lane --out /tmp/r.json",
		"--json --base " + proofCheckArgsTestBase + " --work work_x --actor claude_code:lane --out /tmp/r.json --with-console",
		"--json --base " + proofCheckArgsTestBase + " --work work_x --actor claude_code:lane --wait 90m --out /tmp/r.json",
		"--json --base main --work work_x --actor a:b --out /tmp/r.json --ttl 45m --execution-timeout 2h",
		"--json --base main --work work_x --actor a:b --out /tmp/r.json --execution-timeout=2h",
		"--json --base main --work work_x --actor a:b --out /tmp/r.json --steal --reason stopped --terminated-run ratt_x --termination-evidence art_x",
		"--json --base main --work work_x --actor a:b --out /tmp/r.json --remote-go-test /tmp/route.json --redact-review act_x",
		"--json --repo /tmp/r --base main --work work_x --actor a:b --out /tmp/r.json",
		"--ci",
		"--ci --json --base origin/main --out /tmp/r.json",
		"--ci-console",
		"--ci-console --json --base origin/main --out /tmp/r.json",
		"--dry-run --json --base main",
		"--dry-run --json --base main --with-console",
		"--recover-legacy-retained --json --base main --work work_x --actor a:b --out /tmp/r.json",
		"--timings",
		"--timings --json --dev --window 5 --repo /tmp/r",
		"--timings --presubmit --all-repos --home /tmp/h",
		"--dev",
		"--dev --json --repo /tmp/r --base main --out /tmp/r.json --dry-run",
		"--presubmit --repo /tmp/r --base " + proofCheckArgsTestBase,
		"--presubmit --repo /tmp/r --base " + proofCheckArgsTestBase + " --work work_x --actor a:b --execution-timeout 4h --out /tmp/p.json",
		"--presubmit --repo /tmp/r --base " + proofCheckArgsTestBase + " --work work_x --actor a:b --execution-timeout 4h --wait 30m --out /tmp/p.json --json",
		"--help",
		"--json -h",
		"--presubmit-recover-execution ratt_x --work work_x --actor a:b --reason stopped",
		"--reconcile-quiescent pfr_x --work work_x --actor a:b --expected-run ratt_x",
		"--resume-retained=pfr_x --work work_x --actor a:b",
		"--remote-reconcile res_x --work work_x --actor a:b --cancel",
	} {
		if err := ValidateProofCheckArgs(strings.Fields(args)); err != nil {
			t.Errorf("proof-check %s was refused: %v", args, err)
		}
	}
}

func TestProofCheckRecoveryParsersRefuseUnknownFlag(t *testing.T) {
	for name, run := range map[string]func([]string, io.Writer, io.Writer) int{
		"presubmit-recover": RunPresubmitRecoveryCLI,
		"remote-reconcile":  RunRemoteProofRecoveryCLI,
		"quiescent":         RunQuiescentProofRecoveryCLI,
		"retained": func(args []string, stdout, stderr io.Writer) int {
			return RunRetainedFailedProofRecoveryCLI(args, stdout, stderr, nil)
		},
	} {
		args := map[string]string{
			"presubmit-recover": "--presubmit-recover-execution ratt_x --work work_x --actor a:b --bogus-flag",
			"remote-reconcile":  "--remote-reconcile res_x --work work_x --actor a:b --bogus-flag",
			"quiescent":         "--reconcile-quiescent pfr_x --work work_x --actor a:b --expected-run ratt_x --bogus-flag",
			"retained":          "--resume-retained pfr_x --work work_x --actor a:b --bogus-flag",
		}[name]
		if code := run(strings.Fields(args), io.Discard, io.Discard); code != 2 {
			t.Errorf("%s with an unknown flag exit = %d, want 2", name, code)
		}
	}
}
