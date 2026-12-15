package product

import (
	"fmt"
	"os"
	"strings"
)

const DistributionExperimentEnv = "COMPOUND_EXPERIMENTAL_DISTRIBUTION"

var KnownDistributionGaps = []string{
	"live adapters require explicit v0.2 enrollment and operator acceptance",
	"provider idempotency and observation semantics require real contract verification",
	"automatic cancellation, replacement attempts and transport migration are not supported",
	"synthetic media acceptance does not prove every provider media limit",
}

func RequireDistributionExperiment(verb string) error {
	if strings.TrimSpace(os.Getenv(DistributionExperimentEnv)) == "1" {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s is part of the EXPERIMENTAL distribution loop and is not a supported surface.\n", verb)
	fmt.Fprintf(&b, "Set %s=1 to use it. Known gaps you would be accepting:\n", DistributionExperimentEnv)
	for _, gap := range KnownDistributionGaps {
		fmt.Fprintf(&b, "  - %s\n", gap)
	}
	return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
}
