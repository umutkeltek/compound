package doctor

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Relation string

const (
	RelationEqual         Relation = "equal"
	RelationDescendant    Relation = "descendant"
	RelationAncestor      Relation = "ancestor"
	RelationUnknown       Relation = "unknown"
	RelationNotApplicable Relation = "not_applicable"
)

func IsCompoundSourceCheckout(repoRoot string) bool {
	body, err := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(body), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "module" {
			return fields[1] == "compound"
		}
	}
	return false
}

type BinaryStalenessReport struct {
	InstalledSHA string   `json:"installed_sha"`
	TargetTip    string   `json:"target_tip"`
	Relation     Relation `json:"relation"`
	Stale        bool     `json:"stale"`
	Note         string   `json:"note,omitempty"`
	CheckedAt    string   `json:"checked_at,omitempty"`
}

func RelateSHAs(installed, target string, isAncestor func(parent, child string) (bool, error)) Relation {
	installed = strings.TrimSpace(installed)
	target = strings.TrimSpace(target)
	if installed == "" || target == "" {
		return RelationUnknown
	}
	if strings.EqualFold(installed, target) {
		return RelationEqual
	}
	if strings.HasPrefix(installed, target) || strings.HasPrefix(target, installed) {
		return RelationEqual
	}
	anc, err := isAncestor(installed, target)
	if err != nil {
		return RelationUnknown
	}
	if anc {
		return RelationAncestor
	}
	anc, err = isAncestor(target, installed)
	if err != nil {
		return RelationUnknown
	}
	if anc {
		return RelationDescendant
	}
	return RelationUnknown
}

func ComputeBinaryStaleness(
	repoRoot string,
	installedBinaryPath string,
	versionFn func(string) (string, error),
	parseSHA func(string) string,
	headFn func(string) (string, error),
	isAncestorFn func(parent, child string) (bool, error),
) BinaryStalenessReport {
	report := BinaryStalenessReport{CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	if versionFn == nil || parseSHA == nil || headFn == nil || isAncestorFn == nil {
		report.Relation = RelationUnknown
		report.Note = "internal: nil function dependency passed to ComputeBinaryStaleness"
		return report
	}
	verOut, err := versionFn(installedBinaryPath)
	if err != nil {
		report.Relation = RelationUnknown
		report.Note = fmt.Sprintf("installed binary %s did not respond to `version`: %v", installedBinaryPath, err)
		return report
	}
	report.InstalledSHA = parseSHA(verOut)
	if report.InstalledSHA == "" || strings.EqualFold(report.InstalledSHA, "dev") {
		report.Relation = RelationUnknown
		report.Note = fmt.Sprintf("installed binary %s has no embedded build SHA (predates this feature or built without ldflags)", installedBinaryPath)
		return report
	}
	tip, err := headFn(repoRoot)
	if err != nil || strings.TrimSpace(tip) == "" {
		report.Relation = RelationUnknown
		report.Note = fmt.Sprintf("could not resolve HEAD sha in %s: %v", repoRoot, err)
		return report
	}
	report.TargetTip = tip
	report.Relation = RelateSHAs(report.InstalledSHA, report.TargetTip, isAncestorFn)
	report.Stale = report.Relation == RelationAncestor
	return report
}

var GitIsAncestor = defaultGitIsAncestor

func defaultGitIsAncestor(parent, child string) (bool, error) {
	if strings.TrimSpace(parent) == "" || strings.TrimSpace(child) == "" {
		return false, fmt.Errorf("empty parent or child sha")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", parent, child)
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func ParseInstalledBuildSHA(versionOutput string) string {
	const open = "(build "
	const close = ")"
	idx := strings.Index(versionOutput, open)
	if idx < 0 {
		return ""
	}
	rest := versionOutput[idx+len(open):]
	end := strings.Index(rest, close)
	if end < 0 {
		return ""
	}
	sha := strings.TrimSpace(rest[:end])
	if sha == "" || strings.EqualFold(sha, "dev") {
		return ""
	}
	return sha
}

func InstalledBinaryPath() string {
	if gobin := strings.TrimSpace(os.Getenv("GOBIN")); gobin != "" {
		return filepath.Join(gobin, "compound")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".local", "bin", "compound")
	}
	return filepath.Join(os.Getenv("HOME"), ".local", "bin", "compound")
}

var RunInstalledVersion = defaultRunInstalledVersion

func defaultRunInstalledVersion(binaryPath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, binaryPath, "version").Output()
	return string(out), err
}

var GitHeadSHA = defaultGitHeadSHA

func defaultGitHeadSHA(repoRoot string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", repoRoot, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func RenderBinaryStaleness(stdout io.Writer, r BinaryStalenessReport) {
	fmt.Fprintln(stdout, "\n## binary staleness (is installed binary as new as main?)")
	if r.InstalledSHA == "" && r.TargetTip == "" {
		if r.Note != "" {
			fmt.Fprintf(stdout, "- %s\n", r.Note)
		} else {
			fmt.Fprintln(stdout, "- (could not determine installed SHA and target tip)")
		}
		return
	}
	switch r.Relation {
	case RelationAncestor:
		fmt.Fprintf(stdout, "- STALE: installed=%s, target=%s — run `make install`\n", r.InstalledSHA, r.TargetTip)
	case RelationEqual:
		fmt.Fprintf(stdout, "- fresh: installed=%s matches target=%s\n", r.InstalledSHA, r.TargetTip)
	case RelationDescendant:
		fmt.Fprintf(stdout, "- fresh: installed=%s is ahead of target=%s\n", r.InstalledSHA, r.TargetTip)
	default:
		if r.Note != "" {
			fmt.Fprintf(stdout, "- unknown: installed=%s, target=%s — %s\n", r.InstalledSHA, r.TargetTip, r.Note)
		} else {
			fmt.Fprintf(stdout, "- unknown: installed=%s, target=%s\n", r.InstalledSHA, r.TargetTip)
		}
	}
}
