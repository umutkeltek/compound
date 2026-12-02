package hook

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"compound/internal/home"
)

//go:embed starter_lessons.json
var starterLessonsJSON []byte

const (
	StarterLessonSource = "compound:starter-set"
	StarterLessonsUsage = "usage: compound memory lesson starter [list|on|off] [--json]\n" +
		"  Compound ships a few general lessons (shell and git traps) that are shown before a matching tool call.\n" +
		"  They are not your lessons and never enter your memory; list shows them, off stops them, on brings them back."
)

func StarterLessons() ([]Lesson, error) {
	lessons, err := ParseLessonsJSON(starterLessonsJSON, StarterLessonSource)
	if err != nil {
		return nil, err
	}
	for i := range lessons {
		lessons[i].Source = StarterLessonSource
	}
	return lessons, nil
}

func SetStarterLessons(homePath string, on bool, now time.Time) (LessonIndexBuild, error) {
	sources, err := ReadLessonSources(homePath)
	if err != nil {
		return LessonIndexBuild{}, err
	}
	previous := sources
	sources.Starter = on
	build, err := CompileLessonIndex(homePath, LessonIndexPath(homePath), sources, now)
	if err != nil {
		return build, err
	}
	if _, err := WriteLessonSources(homePath, sources); err != nil {
		if _, undo := CompileLessonIndex(homePath, LessonIndexPath(homePath), previous, now); undo != nil {
			return build, fmt.Errorf("%w; the hook index was built with the starter lessons %s but the setting was not saved (%v); run the same command again", err, onOff(on), undo)
		}
		return build, err
	}
	return build, nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func SeedStarterLessons(homePath string, now time.Time) (bool, error) {
	for _, path := range []string{LessonSourcesPath(homePath), LessonIndexPath(homePath)} {
		if _, err := os.Lstat(path); err == nil {
			return false, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	view, err := lessonView(homePath)
	if err != nil {
		return false, err
	}
	if len(view.Lessons()) > 0 {
		return false, nil
	}
	if _, err := SetStarterLessons(homePath, true, now); err != nil {
		return false, err
	}
	return true, nil
}

func StarterLessonsOn(homePath string) (bool, error) {
	sources, err := ReadLessonSources(homePath)
	if err != nil {
		return false, fmt.Errorf("%w; fix or remove %s, then run `compound memory lesson starter on` or `off`", err, LessonSourcesPath(homePath))
	}
	return sources.Starter, nil
}

func starterLessonsServed(homePath string) (served, indexed bool) {
	index, ok := readPreviousLessonIndex(LessonIndexPath(homePath))
	if !ok {
		return false, false
	}
	return CountStarterLessons(index.Lessons) > 0, true
}

func CountStarterLessons(lessons []Lesson) int {
	n := 0
	for _, lesson := range lessons {
		if lesson.Source == StarterLessonSource {
			n++
		}
	}
	return n
}

func RepairStarterLessons(homePath string, now time.Time) (bool, error) {
	on, err := StarterLessonsOn(homePath)
	if err != nil {
		return false, err
	}
	served, indexed := starterLessonsServed(homePath)
	if served == on || (!indexed && !on) {
		return false, nil
	}
	if _, err := RebuildLessonIndex(homePath, now); err != nil {
		return false, err
	}
	return true, nil
}

func RunStarterLessonsCommand(homePath string, args []string, stdout, stderr io.Writer, now time.Time) int {
	verb, asJSON := "list", false
	for i, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case arg == "-h" || arg == "--help":
			fmt.Fprintln(stdout, StarterLessonsUsage)
			return 0
		case i == 0 && (arg == "list" || arg == "on" || arg == "off"):
			verb = arg
		default:
			fmt.Fprintln(stderr, StarterLessonsUsage)
			return 2
		}
	}
	lessons, err := StarterLessons()
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if verb != "list" {
		if err := home.RequireMutationCompatible(homePath); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		build, err := SetStarterLessons(homePath, verb == "on", now)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		if !asJSON {
			if verb == "on" {
				fmt.Fprintf(stdout, "starter lessons on: %d general lessons are shown before a matching tool call; your own lessons are unchanged\n", len(lessons))
			} else {
				fmt.Fprintln(stdout, "starter lessons off: none of them is shown any more; your own lessons are unchanged")
			}
			fmt.Fprintln(stdout, LessonIndexSummary(build))
		}
	}
	on, err := StarterLessonsOn(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if served, indexed := starterLessonsServed(homePath); served != on && (indexed || on) {
		fmt.Fprintf(stderr, "warning: the setting says %s but the hook index serves them %s; `compound memory lesson starter %s` repairs it\n", onOff(on), onOff(served), onOff(on))
	}
	if asJSON {
		type row struct {
			ID      string   `json:"id"`
			Tools   []string `json:"tools"`
			Pattern string   `json:"pattern"`
			Apply   string   `json:"apply"`
		}
		rows := make([]row, 0, len(lessons))
		for _, l := range lessons {
			rows = append(rows, row{l.ID, l.Tools, l.Pattern, l.Apply})
		}
		out, _ := json.Marshal(map[string]any{"on": on, "source": StarterLessonSource, "lessons": rows})
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	if verb != "list" {
		return 0
	}
	state := "off (`compound memory lesson starter on` turns them on)"
	if on {
		state = "on (`compound memory lesson starter off` turns them off)"
	}
	fmt.Fprintf(stdout, "Starter lessons that ship with Compound: %s\n", state)
	for _, l := range lessons {
		fmt.Fprintf(stdout, "- %s [%s]: %s\n", l.ID, strings.Join(l.Tools, ","), l.Apply)
	}
	return 0
}
