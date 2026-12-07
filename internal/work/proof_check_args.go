package work

import (
	"fmt"
	"slices"
	"strings"
)

var proofCheckTimingsBooleanFlags = map[string]bool{
	"--timings":   true,
	"--json":      true,
	"--dev":       true,
	"--presubmit": true,
	"--all-repos": true,
}

var proofCheckTimingsValueFlags = map[string]bool{
	"--repo":   true,
	"--home":   true,
	"--window": true,
}

var proofCheckCanonicalBooleanFlags = map[string]bool{
	"--json":                    true,
	"--dry-run":                 true,
	"--ci":                      true,
	"--ci-console":              true,
	"--recover-legacy-retained": true,
	"--steal":                   true,
	ProofCheckWithConsoleFlag:   true,
}

var proofCheckCanonicalValueFlags = map[string]bool{
	"--repo":                       true,
	"--base":                       true,
	"--out":                        true,
	"--work":                       true,
	"--actor":                      true,
	"--ttl":                        true,
	"--wait":                       true,
	"--reason":                     true,
	"--terminated-run":             true,
	"--termination-evidence":       true,
	"--remote-go-test":             true,
	"--redact-review":              true,
	ProofCheckExecutionTimeoutFlag: true,
}

var proofCheckCanonicalInlineValueFlags = map[string]bool{
	ProofCheckExecutionTimeoutFlag: true,
}

func ValidateProofCheckArgs(args []string) error {
	switch {
	case HasProofRecoveryFlag(args, PresubmitRecoveryFlag),
		HasProofRecoveryFlag(args, "--reconcile-quiescent"),
		HasProofRecoveryFlag(args, "--resume-retained"),
		slices.Contains(args, "--remote-reconcile"),
		slices.Contains(args, "--help"),
		slices.Contains(args, "-h"):
		return nil
	case IsGovernedPresubmitArgs(args):
		return ValidateProofCheckNonCertifyingArgs(args)
	case slices.Contains(args, "--timings"):
		return validateProofCheckKnownFlags("--timings", args, proofCheckTimingsBooleanFlags, proofCheckTimingsValueFlags, nil)
	case ProofCheckNonCertifyingMode(args) != "":
		return ValidateProofCheckNonCertifyingArgs(args)
	}
	return validateProofCheckKnownFlags(proofCheckCanonicalModeName(args), args, proofCheckCanonicalBooleanFlags, proofCheckCanonicalValueFlags, proofCheckCanonicalInlineValueFlags)
}

func proofCheckCanonicalModeName(args []string) string {
	for _, mode := range []string{"--recover-legacy-retained", "--ci-console", "--ci", "--dry-run"} {
		if slices.Contains(args, mode) {
			return mode
		}
	}
	return "full check"
}

func validateProofCheckKnownFlags(mode string, args []string, booleanFlags, valueFlags, inlineValueFlags map[string]bool) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if booleanFlags[arg] {
			continue
		}
		if valueFlags[arg] {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
			}
			continue
		}
		if name, _, ok := strings.Cut(arg, "="); ok && inlineValueFlags[name] {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("unknown flag %s for proof-check %s; run compound proof-check --help", arg, mode)
		}
		return fmt.Errorf("unexpected argument %q for proof-check %s", arg, mode)
	}
	return nil
}
