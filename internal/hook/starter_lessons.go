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
	sources.Starter = on
	if _, err := WriteLessonSources(homePath, sources); err != nil {
		return LessonIndexBuild{}, err
	}
	return RebuildLessonIndex(homePath, now)
}

func SeedStarterLessons(homePath string, now time.Time) (bool, error) {
	for _, path := range []string{LessonSourcesPath(homePath), LessonIndexPath(homePath)} {
		if _, err := os.Lstat(path); err == nil {
			return false, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	if _, err := SetStarterLessons(homePath, true, now); err != nil {
		return false, err
	}
	return true, nil
}

func StarterLessonsOn(homePath string) bool {
	sources, err := ReadLessonSources(homePath)
	return err == nil && sources.Starter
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
	on := StarterLessonsOn(homePath)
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
