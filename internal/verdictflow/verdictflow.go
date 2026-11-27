package verdictflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"compound/internal/reviewartifact"

	"gopkg.in/yaml.v3"
)

type PlanArtifacts struct {
	PlanPath       string
	ReviewPath     string
	ReviewYAMLPath string
}

func RecordPlan(homePath, area, planID, indent string, plan any, markdown, reviewYAML string) (PlanArtifacts, error) {
	dir, err := reviewartifact.Dir(homePath, area)
	if err != nil {
		return PlanArtifacts{}, err
	}
	paths := PlanArtifacts{
		PlanPath:       filepath.Join(dir, planID+".json"),
		ReviewPath:     filepath.Join(dir, planID+".md"),
		ReviewYAMLPath: filepath.Join(dir, planID+".review.yaml"),
	}
	if _, err := reviewartifact.Write(homePath, area, planID, plan, indent, markdown); err != nil {
		return paths, err
	}
	if _, err := reviewartifact.WriteRaw(homePath, area, planID+".review.yaml", []byte(reviewYAML)); err != nil {
		return paths, err
	}
	return paths, nil
}

func LoadReview[T any](path string) (T, error) {
	return LoadReviewWithContext[T](path, "")
}

func LoadReviewWithContext[T any](path, description string) (T, error) {
	var review T
	err := DecodeReview(path, &review, description)
	if err != nil {
		var zero T
		return zero, err
	}
	return review, nil
}

func DecodeReview(path string, review any, description string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	err = yaml.Unmarshal(data, review)
	if err != nil && description != "" {
		return fmt.Errorf("parse %s %s: %w", description, path, err)
	}
	return err
}

func AnnotateQueue(report *reviewartifact.QueueReport, area string, annotate func(*reviewartifact.QueueItem)) {
	if report == nil {
		return
	}
	for i := range report.Items {
		item := &report.Items[i]
		if item.Area != area {
			continue
		}
		annotate(item)
	}
}

func LatestReviewedFromExtras[T any](paths []string, valid func(T) bool, id func(T) string, createdAt func(T) string) (T, bool) {
	var found T
	hasWinner := false
	for _, path := range paths {
		if !strings.HasSuffix(path, ".reviewed.json") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var report T
		if err := json.Unmarshal(data, &report); err != nil {
			continue
		}
		if !valid(report) || id(report) == "" {
			continue
		}
		if !hasWinner || createdAt(report) > createdAt(found) {
			found = report
			hasWinner = true
		}
	}
	return found, hasWinner
}

func Compact(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !strings.HasPrefix(value, "TODO") {
			out = append(out, value)
		}
	}
	return out
}

func OneOf(value string, allowed []string) bool {
	value = strings.TrimSpace(value)
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func ShellJoin(args []string) string {
	parts := make([]string, 0, len(args))
	for _, arg := range args {
		parts = append(parts, shellArg(arg))
	}
	return strings.Join(parts, " ")
}

func shellArg(arg string) string {
	if arg == "" {
		return "''"
	}
	if strings.ContainsAny(arg, " \t\n\"'\\$`") {
		return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
	}
	return arg
}
