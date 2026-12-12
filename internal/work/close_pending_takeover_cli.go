package work

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

const ClosePendingTakeoverUsage = "usage: compound work close-takeover <work_id> --actor A --reason R [--min-age 24h] [--dry-run | --yes --frame sha256:DIGEST --mode finish|handover] [--json]\n  finishes a frozen close (.close-pending) whose holder is gone, or archives it for a new close.\n  default is dry-run: prints the mode (finish or handover), the frame digest and what drifted.\n  --yes needs the frame digest and mode from the dry run; every takeover archives the frame and writes a record and a policy decision; the work log gets a takeover event unless the frozen close event is already there."

type closePendingTakeoverCLIOptions struct {
	workID  string
	input   ClosePendingTakeoverInput
	jsonOut bool
}

func ClosePendingTakeoverCLIRequiresWritableStore(args []string) bool {
	parsed, err := parseClosePendingTakeoverCLIArgs(args)
	return err == nil && parsed.input.Apply
}

func parseClosePendingTakeoverCLIArgs(args []string) (closePendingTakeoverCLIOptions, error) {
	var parsed closePendingTakeoverCLIOptions
	var dryRun bool
	value := func(i *int, name string) (string, error) {
		if *i+1 >= len(args) || strings.HasPrefix(args[*i+1], "--") {
			return "", fmt.Errorf("%s requires a value", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		var err error
		switch arg := args[i]; arg {
		case "--actor", "--by":
			parsed.input.Actor, err = value(&i, arg)
		case "--reason":
			parsed.input.Reason, err = value(&i, arg)
		case "--frame":
			parsed.input.FrameSHA256, err = value(&i, arg)
		case "--mode":
			parsed.input.Mode, err = value(&i, arg)
		case "--min-age":
			var text string
			if text, err = value(&i, arg); err == nil {
				parsed.input.MinAge, err = time.ParseDuration(text)
			}
		case "--yes":
			parsed.input.Apply = true
		case "--dry-run":
			dryRun = true
		case "--json":
			parsed.jsonOut = true
		default:
			if strings.HasPrefix(arg, "-") || parsed.workID != "" {
				return parsed, fmt.Errorf("unexpected argument %q", arg)
			}
			parsed.workID = arg
		}
		if err != nil {
			return parsed, err
		}
	}
	if parsed.workID == "" {
		return parsed, fmt.Errorf("close-takeover requires <work_id>")
	}
	if dryRun && parsed.input.Apply {
		return parsed, fmt.Errorf("--dry-run and --yes are mutually exclusive")
	}
	if (parsed.input.FrameSHA256 != "" || parsed.input.Mode != "") && !parsed.input.Apply {
		return parsed, fmt.Errorf("--frame and --mode require --yes")
	}
	return parsed, nil
}

func RunWorkClosePendingTakeoverCLI(args []string, store *Store, homePath string, now time.Time, stdout, stderr io.Writer) int {
	parsed, err := parseClosePendingTakeoverCLIArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n%s\n", err, ClosePendingTakeoverUsage)
		return 2
	}
	probe := NewDefaultSweepStaleProbe(homePath)
	probe.AttemptLivenessThreshold = parsed.input.MinAge
	if probe.AttemptLivenessThreshold == 0 {
		probe.AttemptLivenessThreshold = DefaultClosePendingTakeoverMinAge
	}
	parsed.input.Probe = probe
	result, runErr := store.TakeOverClosePending(parsed.workID, parsed.input, now)
	if parsed.jsonOut {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			fmt.Fprintf(stderr, "error: encode close-takeover: %v\n", err)
			return 1
		}
	} else if result.FrameSHA256 != "" {
		fmt.Fprintf(stdout, "work %s: frozen close by %s (%s, %s) frozen %s, %s ago\n", result.WorkID, result.FrozenActor, result.FrozenOutcome, result.FrozenMoveType, result.FrozenAt, result.Age)
		fmt.Fprintf(stdout, "frame %s\n", result.FrameSHA256)
		if result.Mode != "" {
			fmt.Fprintf(stdout, "mode %s: %s\n", result.Mode, result.ModeReason)
		}
		for _, drift := range result.Drifted {
			fmt.Fprintf(stdout, "  drifted: %s\n", drift)
		}
		if result.RecordPath != "" {
			fmt.Fprintf(stdout, "record %s (applied=%v, state %s)\n", result.RecordPath, result.Applied, result.FinalState)
		}
		if result.Next != "" && (result.Applied || !parsed.input.Apply) {
			fmt.Fprintf(stdout, "next: %s\n", result.Next)
		}
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "error: work close-takeover: %v\n", runErr)
		return 1
	}
	if !parsed.input.Apply && !parsed.jsonOut {
		fmt.Fprintf(stdout, "dry run: apply with --yes --frame %s --mode %s\n", result.FrameSHA256, result.Mode)
	}
	return 0
}
