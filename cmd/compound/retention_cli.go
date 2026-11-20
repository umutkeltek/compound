package main

// `compound retention` — the read-only surface a storage controller calls.
// The controller supplies the consumer's published thresholds. Compound inventories declared
// artifact classes and returns a plan; it never reclaims anything itself.
//
// The body lives in internal/policy.RetentionCLI so the cmd-compound-budget
// gate can ratchet DOWN — verb bodies move to existing internal/ organs,
// not raise the ceiling. The wrapper here is intentionally thin: it just
// delegates the argv + exit code through to the policy package and exits.

import (
	"os"

	"compound/internal/home"
	"compound/internal/policy"
)

func cmdRetention(args []string) {
	// `pack` belongs to the home layout owner: it writes bundles under the
	// home and every store reader resolves them through internal/home.
	if len(args) > 0 && args[0] == "pack" {
		os.Exit(home.RetentionPackCLI(args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(policy.RetentionCLI(args, os.Stdout, os.Stderr))
}
