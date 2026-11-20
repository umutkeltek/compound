package home

// `compound retention pack` — pack old files of a declared store into verified
// day bundles. DRY RUN IS THE DEFAULT; only --yes writes. cmd/compound routes
// the subcommand here (retention's other subcommands live in internal/policy).

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// PackUsage is the help text of `compound retention pack`.
func PackUsage() string {
	return "usage: compound retention pack --class ID [--older-than DUR] [--yes] [--json] [--home DIR]\n" +
		"  pack files older than DUR (default and floor 30d) of one store into verified day bundles\n" +
		"  under " + PackRootRel + "/<class>/; readers resolve packed files transparently.\n" +
		"    --class ID         required; one of " + strings.Join(PackClassIDs(), ", ") + "\n" +
		"    --older-than DUR   age floor (e.g. 30d, 45d); cannot go below the class floor\n" +
		"    --yes              write bundles and remove the packed originals; absent = dry run\n" +
		"    --json             print the report as JSON\n" +
		"    --home DIR         target home (default: $COMPOUND_HOME)\n"
}

// RetentionPackCLI is the body of `compound retention pack`; args follow "pack".
func RetentionPackCLI(args []string, stdout, stderr io.Writer) int {
	var classID, olderRaw, homeFlag string
	var yes, asJSON bool
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-h", "--help":
			fmt.Fprint(stdout, PackUsage())
			return 0
		case "--yes":
			yes = true
		case "--json":
			asJSON = true
		case "--class", "--older-than", "--home":
			if i+1 >= len(args) {
				fmt.Fprintf(stderr, "retention pack: %s needs a value\n%s", a, PackUsage())
				return 2
			}
			i++
			switch a {
			case "--class":
				if classID != "" {
					fmt.Fprintln(stderr, "retention pack: exactly one --class")
					return 2
				}
				classID = args[i]
			case "--older-than":
				olderRaw = args[i]
			default:
				homeFlag = args[i]
			}
		default:
			fmt.Fprintf(stderr, "retention pack: unknown argument %q\n%s", a, PackUsage())
			return 2
		}
	}
	if classID == "" {
		fmt.Fprintf(stderr, "retention pack: --class is required (one of %s)\n", strings.Join(PackClassIDs(), ", "))
		return 2
	}
	class, ok := PackClassByID(classID)
	if !ok {
		fmt.Fprintf(stderr, "retention pack: unknown class %q (one of %s)\n", classID, strings.Join(PackClassIDs(), ", "))
		return 1
	}
	olderThan := class.AgeFloor
	if strings.TrimSpace(olderRaw) != "" {
		parsed, err := parsePackDuration(olderRaw)
		if err != nil {
			fmt.Fprintf(stderr, "retention pack: --older-than: %v\n", err)
			return 1
		}
		olderThan = parsed
	}
	homePath, err := Resolve(homeFlag)
	if err != nil {
		fmt.Fprintf(stderr, "retention pack: resolve COMPOUND_HOME: %v\n", err)
		return 1
	}
	if err := RequireMutationCompatible(homePath); err != nil {
		fmt.Fprintf(stderr, "retention pack: refusing %s: %v\n", homePath, err)
		return 1
	}
	report, runErr := PackStore(homePath, PackOptions{ClassID: class.ID, OlderThan: olderThan, Now: time.Now().UTC(), DryRun: !yes})
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(stderr, "retention pack: %v\n", err)
			return 1
		}
	} else {
		writePackText(stdout, homePath, report)
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "retention pack: %v\n", runErr)
		return 1
	}
	return 0
}

func parsePackDuration(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if days, ok := strings.CutSuffix(raw, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q (use 30d or a Go duration)", raw)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use 30d or a Go duration)", raw)
	}
	return d, nil
}

func writePackText(w io.Writer, homePath string, r PackReport) {
	fmt.Fprintln(w, "# retention pack")
	fmt.Fprintf(w, "- home: %s\n", homePath)
	fmt.Fprintf(w, "- class: %s (store %s, bundles in %s)\n", r.Class, r.Root, r.PackDir)
	fmt.Fprintf(w, "- older-than: %s (files modified before %s)\n", r.OlderThan, r.Cutoff)
	fmt.Fprintf(w, "- dry-run: %v\n", r.DryRun)
	fmt.Fprintf(w, "- eligible: %d files, %d bytes, in %d days\n", r.Eligible, r.EligibleBytes, len(r.Days))
	fmt.Fprintf(w, "- kept loose: %d recent, %d not packable (temp name, link, or not a regular file)\n", r.SkippedRecent, r.SkippedOther)
	fmt.Fprintf(w, "- store entries: %d -> %d (loose %d -> %d, pack files %d -> %d)\n",
		r.EntriesBefore, r.EntriesAfter, r.LooseBefore, r.LooseAfter, r.PackFilesBefore, r.PackFilesAfter)
	if !r.DryRun {
		fmt.Fprintf(w, "- packed: %d files, %d bytes, into %d bundles\n", r.Packed, r.PackedBytes, r.BundlesCreated)
	}
	for _, rec := range r.Recovered {
		fmt.Fprintf(w, "- interrupted commit: %s\n", rec)
	}
	if r.ReceiptPath != "" {
		fmt.Fprintf(w, "- receipt: %s\n", r.ReceiptPath)
	}
	if r.DryRun {
		fmt.Fprintln(w, "- note: dry run; rerun with --yes to pack")
	}
}
