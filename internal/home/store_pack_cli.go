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
		"       compound retention pack --class ID (--to-cold | --from-cold | --to-nas | --from-nas | --check-nas) [--nas-older-than DUR] [--bundle NAME]... [--limit N] [--yes] [--json] [--home DIR]\n" +
		"  pack files older than DUR of one store into verified day bundles under " + PackRootRel + "/<class>/;\n" +
		"  readers resolve packed files transparently. The default and floor is 30d; for a class with a\n" +
		"  cold floor (artifacts, private-artifacts: 7d) it is that floor while config/home.yaml names a reachable cold_root,\n" +
		"  and then the bundle tars are written to the cold root, not the home. A cold_root that is set\n" +
		"  but not reachable makes the run refuse.\n" +
		"    --class ID         required; one of " + strings.Join(PackClassIDs(), ", ") + "\n" +
		"    --older-than DUR   age floor (e.g. 30d, 45d); cannot go below the class floor in effect\n" +
		"    --to-cold          move existing bundle tars from the home to the cold root (checked copy)\n" +
		"    --from-cold        bring cold or NAS bundle tars back into the home\n" +
		"    --to-nas           move eligible cold tars to pack_nas_root\n" +
		"    --nas-older-than DUR  --to-nas or --check-nas only: UTC bundle day older than 2d to 30d (default 30d)\n" +
		"    --check-nas        copy one eligible tar and verify a temporary restore, keeping the original\n" +
		"    --from-nas         restore checked NAS tars to the cold root, keeping the NAS copy\n" +
		"    --bundle NAME      when relocating: move only this bundle (repeatable); each move's\n" +
		"                       receipt names the exact command that undoes it\n" +
		"    --limit N          when relocating: move at most N bundles\n" +
		"    --yes              write; absent = dry run\n" +
		"    --json             print the report as JSON\n" +
		"    --home DIR         target home (default: $COMPOUND_HOME)\n"
}

// RetentionPackCLI is the body of `compound retention pack`; args follow "pack".
func RetentionPackCLI(args []string, stdout, stderr io.Writer) int {
	var classID, olderRaw, homeFlag, limitRaw string
	var yes, asJSON bool
	var nasMinDays int
	var direction string
	var bundles []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-h", "--help":
			fmt.Fprint(stdout, PackUsage())
			return 0
		case "--yes":
			yes = true
		case "--json":
			asJSON = true
		case "--to-cold", "--from-cold", "--to-nas", "--from-nas", "--check-nas":
			if direction != "" && direction != a {
				fmt.Fprintln(stderr, "retention pack: choose one relocation direction")
				return 2
			}
			direction = a
		case "--class", "--older-than", "--nas-older-than", "--home", "--limit", "--bundle":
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
			case "--nas-older-than":
				days, ok := strings.CutSuffix(args[i], "d")
				n, err := strconv.ParseUint(days, 10, 8)
				if nasMinDays != 0 || !ok || err != nil || !validNASMinDays(int(n)) {
					fmt.Fprintln(stderr, "retention pack: specify --nas-older-than once in whole days (2d to 30d)")
					return 2
				}
				nasMinDays = int(n)
			case "--limit":
				limitRaw = args[i]
			case "--bundle":
				bundles = append(bundles, args[i])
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
	if nasMinDays != 0 && direction != "--to-nas" && direction != "--check-nas" {
		fmt.Fprintln(stderr, "retention pack: --nas-older-than requires --to-nas or --check-nas")
		return 2
	}
	relocate := direction != ""
	if relocate && strings.TrimSpace(olderRaw) != "" {
		fmt.Fprintln(stderr, "retention pack: --older-than does not apply to relocation")
		return 2
	}
	if !relocate && (limitRaw != "" || len(bundles) > 0) {
		fmt.Fprintln(stderr, "retention pack: --limit and --bundle apply only to relocation")
		return 2
	}
	limit := 0
	if limitRaw != "" {
		n, err := strconv.Atoi(limitRaw)
		if err != nil || n < 1 {
			fmt.Fprintf(stderr, "retention pack: --limit must be a whole number of 1 or more, got %q\n", limitRaw)
			return 2
		}
		limit = n
	}
	var olderThan time.Duration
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
	if relocate {
		report, runErr := RelocatePackBundles(homePath, RelocateOptions{
			ClassID: class.ID, ToCold: direction == "--to-cold", ToNAS: direction == "--to-nas", FromNAS: direction == "--from-nas", CheckNAS: direction == "--check-nas",
			NASMinDays: nasMinDays, Limit: limit, Bundles: bundles, DryRun: !yes,
		})
		if asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(report); err != nil {
				fmt.Fprintf(stderr, "retention pack: %v\n", err)
				return 1
			}
		} else {
			writeRelocateText(stdout, homePath, report)
		}
		if runErr != nil {
			fmt.Fprintf(stderr, "retention pack: %v\n", runErr)
			return 1
		}
		return 0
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
	if r.TarDir != "" {
		fmt.Fprintf(w, "- bundle tars go to the cold root: %s\n", r.TarDir)
	}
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

func writeRelocateText(w io.Writer, homePath string, r RelocateReport) {
	fmt.Fprintln(w, "# retention pack: move bundle tars")
	fmt.Fprintf(w, "- home: %s\n", homePath)
	fmt.Fprintf(w, "- class: %s, direction: %s\n", r.Class, r.Direction)
	fmt.Fprintf(w, "- from: %s\n- to: %s\n", r.From, r.To)
	fmt.Fprintf(w, "- dry-run: %v\n", r.DryRun)
	fmt.Fprintf(w, "- bundles here to move: %d, %d bytes\n", r.Candidates, r.CandidateBytes)
	if len(r.SkippedNAS) > 0 {
		fmt.Fprintf(w, "- skipped unavailable NAS bundles: %s\n", strings.Join(r.SkippedNAS, ", "))
	}
	if r.Direction == "check-nas" {
		if r.Checked != nil {
			fmt.Fprintf(w, "- restored and verified %s (%d bytes, SHA-256 %s) with the original retained\n", r.Checked.Bundle, r.Checked.Bytes, r.Checked.SHA256)
		} else if r.DryRun {
			fmt.Fprintln(w, "- dry run, rerun with --yes to verify one restore")
		} else {
			fmt.Fprintln(w, "- no restore verified")
		}
		return
	}
	verb := "moved"
	if r.DryRun {
		verb = "would move"
	}
	fmt.Fprintf(w, "- %s: %d bundles, %d bytes\n", verb, len(r.Moved), r.MovedBytes)
	for _, b := range r.Moved {
		fmt.Fprintf(w, "  - %s %d %s\n    undo: %s\n", b.Bundle, b.Bytes, b.SHA256, b.Undo)
	}
	if r.ReceiptPath != "" {
		fmt.Fprintf(w, "- receipt: %s\n", r.ReceiptPath)
	}
	if r.DryRun {
		fmt.Fprintln(w, "- note: dry run; rerun with --yes to move")
	}
}
